package server

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func setup(token string) (*clock, http.Handler) {
	c := &clock{time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	return c, Handler(NewStore(time.Minute, 3600, c.now), token) // 1 USD per GPU second
}

func do(h http.Handler, method, path, body, auth string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func send(t *testing.T, h http.Handler, node string, utils ...float64) {
	t.Helper()
	r := api.Report{Node: node}
	for i, u := range utils {
		r.GPUs = append(r.GPUs, api.GPU{Index: i, UtilPct: u, MemTotalMiB: 100, PowerW: 360})
	}
	body, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if w := do(h, "POST", "/v1/samples", string(body), ""); w.Code != http.StatusNoContent {
		t.Fatalf("POST: %d %s", w.Code, w.Body)
	}
}

func get[T any](t *testing.T, h http.Handler, path string) T {
	t.Helper()
	var v T
	w := do(h, "GET", path, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEmpty(t *testing.T) {
	_, h := setup("")
	for path, want := range map[string]string{
		"/v1/overview":        `"nodes":[]`,
		"/v1/history":         `"points":[]`,
		"/v1/recommendations": `"items":[]`,
	} {
		if w := do(h, "GET", path, "", ""); !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %s", path, w.Body)
		}
	}
}

func TestToken(t *testing.T) {
	_, h := setup("secret")
	for _, tc := range []struct {
		method, path, auth string
		want               int
	}{
		{"GET", "/v1/overview", "", 401},
		{"GET", "/v1/history", "Bearer wrong", 401},
		{"GET", "/v1/recommendations", "secret", 401},
		{"POST", "/v1/samples", "", 401},
		{"GET", "/v1/overview", "Bearer secret", 200},
	} {
		if w := do(h, tc.method, tc.path, "", tc.auth); w.Code != tc.want {
			t.Errorf("%s %s %q: %d, want %d", tc.method, tc.path, tc.auth, w.Code, tc.want)
		}
	}
}

func TestBadRequests(t *testing.T) {
	_, h := setup("")
	ok := `{"index":0,"utilPct":1}`
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"not json", "x", 400},
		{"no node", `{"gpus":[` + ok + `]}`, 400},
		{"no gpus", `{"node":"a"}`, 400},
		{"util", `{"node":"a","gpus":[{"utilPct":101}]}`, 400},
		{"negative power", `{"node":"a","gpus":[{"powerW":-1}]}`, 400},
		{"memory", `{"node":"a","gpus":[{"memUsedMiB":2,"memTotalMiB":1}]}`, 400},
		{"duplicate", `{"node":"a","gpus":[` + ok + `,` + ok + `]}`, 400},
		{"trailing", `{"node":"a","gpus":[` + ok + `]}{}`, 400},
		{"too large", `{"node":"` + strings.Repeat("a", maxBodyBytes) + `"}`, 413},
	} {
		if w := do(h, "POST", "/v1/samples", tc.body, ""); w.Code != tc.want {
			t.Errorf("%s: %d %s", tc.name, w.Code, w.Body)
		}
	}
	for _, q := range []string{"0", "1441", "x"} {
		if w := do(h, "GET", "/v1/history?minutes="+q, "", ""); w.Code != 400 {
			t.Errorf("minutes=%s: %d", q, w.Code)
		}
	}
}

func TestStatesAndMoney(t *testing.T) {
	c, h := setup("")
	send(t, h, "a", 90, 0)
	o := get[api.Overview](t, h, "/v1/overview")
	if o.Nodes[0].GPUs[1].State != api.StateCooling || o.Totals.Busy != 2 {
		t.Fatalf("start: %+v", o)
	}
	for range 7 { // 70 s: idle from 60 s, so one 10 s interval is counted
		c.advance(10 * time.Second)
		send(t, h, "a", 90, 0)
	}
	o = get[api.Overview](t, h, "/v1/overview")
	g := o.Nodes[0].GPUs[1]
	if g.State != api.StateIdle || g.IdleSinceSec != 70 || o.Totals.Idle != 1 || o.Totals.IdleCostPerHourUSD != 3600 {
		t.Fatalf("idle: %+v", o)
	}
	if math.Abs(o.Totals.WastedUSD-10) > 1e-9 || math.Abs(o.Totals.IdleKWh-0.001) > 1e-9 || o.Totals.ObservedSec != 70 {
		t.Fatalf("money: %+v", o.Totals)
	}

	// Offline: nothing accumulates, no totals, no advice.
	c.advance(time.Hour)
	o = get[api.Overview](t, h, "/v1/overview")
	if o.Nodes[0].State != api.StateOffline || o.Totals.GPUs != 0 || math.Abs(o.Totals.WastedUSD-10) > 1e-9 {
		t.Fatalf("offline: %+v", o)
	}
	if r := get[api.Recommendations](t, h, "/v1/recommendations"); len(r.Items) != 0 {
		t.Fatalf("offline advice: %+v", r)
	}
	// Back again: the gap is not counted and idleness starts over.
	send(t, h, "a", 90, 0)
	o = get[api.Overview](t, h, "/v1/overview")
	if o.Nodes[0].GPUs[1].State != api.StateCooling || math.Abs(o.Totals.WastedUSD-10) > 1e-9 {
		t.Fatalf("back: %+v", o)
	}

	// After 24 h everything is forgotten.
	c.advance(25 * time.Hour)
	o = get[api.Overview](t, h, "/v1/overview")
	if len(o.Nodes) != 0 || o.Totals.WastedUSD != 0 || o.Totals.ObservedSec != 86400 {
		t.Fatalf("retention: %+v", o)
	}
	if p := get[api.History](t, h, "/v1/history?minutes=1440").Points; len(p) != 0 {
		t.Fatalf("history kept: %d", len(p))
	}
}

func TestHistory(t *testing.T) {
	c, h := setup("")
	for range 120 {
		send(t, h, "a", 40)
		send(t, h, "b", 60)
		c.advance(time.Second)
	}
	p := get[api.History](t, h, "/v1/history").Points
	if len(p) != 12 || p[11].AvgUtilPct != 50 || p[11].PowerW != 720 || !p[0].Time.Before(p[11].Time) {
		t.Fatalf("history: %d %+v", len(p), p)
	}
	if p := get[api.History](t, h, "/v1/history?minutes=1").Points; len(p) != 6 {
		t.Fatalf("last minute: %d", len(p))
	}
}

func TestKeepAwake(t *testing.T) {
	c, h := setup("")
	has := func() bool {
		for _, r := range get[api.Recommendations](t, h, "/v1/recommendations").Items {
			if r.Type == api.RecKeepAwake {
				return true
			}
		}
		return false
	}
	send(t, h, "a", 10)
	c.advance(10 * time.Second)
	send(t, h, "a", 10)
	send(t, h, "b", 100) // a new busy node is not a rise
	if has() {
		t.Fatal("keep_awake because a node joined")
	}
	c.advance(10 * time.Second)
	send(t, h, "a", 50)
	send(t, h, "b", 100)
	if !has() {
		t.Fatal("no keep_awake after a rise of 20 points")
	}
	for range 40 { // flat for longer than the window
		c.advance(10 * time.Second)
		send(t, h, "a", 50)
		send(t, h, "b", 100)
	}
	if has() {
		t.Fatal("keep_awake after load levelled off")
	}
}

func TestConcurrent(t *testing.T) {
	_, h := setup("")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				do(h, "POST", "/v1/samples", `{"node":"a","gpus":[{"index":0}]}`, "")
				do(h, "GET", "/v1/overview", "", "")
				do(h, "GET", "/v1/recommendations", "", "")
				do(h, "GET", "/v1/history", "", "")
			}
		}()
	}
	wg.Wait()
}
