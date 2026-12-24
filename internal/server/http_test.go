package server

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// open opens the database at path with a price of 1 EUR per GPU second.
func open(t *testing.T, path string, c *clock) *Store {
	t.Helper()
	s, err := Open(path, Options{IdleAfter: time.Minute, HourlyPrice: 3600, Currency: "EUR", SleepAfter: 30 * time.Minute, WakeTime: 5 * time.Minute}, c.now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newClock() *clock { return &clock{time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)} }

func setup(t *testing.T, token string) (*clock, http.Handler) {
	c := newClock()
	return c, Handler(open(t, filepath.Join(t.TempDir(), "test.db"), c), token)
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
	_, h := setup(t, "")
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
	_, h := setup(t, "secret")
	for _, tc := range []struct {
		method, path, auth string
		want               int
	}{
		{"GET", "/v1/overview", "", 401},
		{"GET", "/v1/history", "Bearer wrong", 401},
		{"GET", "/v1/recommendations", "secret", 401},
		{"POST", "/v1/samples", "", 401},
		{"POST", "/v1/samples", "Bearer wrong", 401},
		{"POST", "/v1/samples", basic("secret"), 401},
		{"POST", "/v1/samples", "Bearer secret", 400}, // let in, empty body
		{"GET", "/v1/overview", "Bearer secret", 200},
		{"GET", "/v1/overview", basic("secret"), 200},
		{"GET", "/v1/overview", basic("wrong"), 401},
		{"GET", "/v1/report", "", 401},
		{"GET", "/v1/report", basic("secret"), 200},
		{"GET", "/", "", 401},
		{"HEAD", "/", "", 401},
		{"GET", "/", basic("secret"), 200},
		{"GET", "/", "Bearer secret", 200},
	} {
		if w := do(h, tc.method, tc.path, "", tc.auth); w.Code != tc.want {
			t.Errorf("%s %s %q: %d, want %d", tc.method, tc.path, tc.auth, w.Code, tc.want)
		} else if challenged := w.Header().Get("WWW-Authenticate") != ""; challenged != (w.Code == 401 && tc.method != "POST") {
			t.Errorf("%s %s %q: challenge %t", tc.method, tc.path, tc.auth, challenged)
		}
	}
}

func TestBadRequests(t *testing.T) {
	_, h := setup(t, "")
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
	for _, q := range []string{"0", "43201", "x"} {
		if w := do(h, "GET", "/v1/history?minutes="+q, "", ""); w.Code != 400 {
			t.Errorf("minutes=%s: %d", q, w.Code)
		}
	}
}

func TestStatesAndMoney(t *testing.T) {
	c, h := setup(t, "")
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
	if g.State != api.StateIdle || g.IdleSinceSec != 70 || o.Totals.Idle != 1 || o.Totals.IdleCostPerHour != 3600 {
		t.Fatalf("idle: %+v", o)
	}
	if math.Abs(o.Totals.WastedCost-10) > 1e-9 || math.Abs(o.Totals.IdleKWh-0.001) > 1e-9 || o.Totals.ObservedSec != 70 {
		t.Fatalf("money: %+v", o.Totals)
	}

	// Offline: nothing accumulates, no totals, no advice.
	c.advance(time.Hour)
	o = get[api.Overview](t, h, "/v1/overview")
	if o.Nodes[0].State != api.StateOffline || o.Totals.GPUs != 0 || math.Abs(o.Totals.WastedCost-10) > 1e-9 {
		t.Fatalf("offline: %+v", o)
	}
	if r := get[api.Recommendations](t, h, "/v1/recommendations"); len(r.Items) != 0 {
		t.Fatalf("offline advice: %+v", r)
	}
	// Back again: the gap is not counted and idleness starts over.
	send(t, h, "a", 90, 0)
	o = get[api.Overview](t, h, "/v1/overview")
	if o.Nodes[0].GPUs[1].State != api.StateCooling || math.Abs(o.Totals.WastedCost-10) > 1e-9 {
		t.Fatalf("back: %+v", o)
	}

	// After 24 h the node leaves the list, but the totals stay for 30 days.
	c.advance(25 * time.Hour)
	o = get[api.Overview](t, h, "/v1/overview")
	if len(o.Nodes) != 0 || math.Abs(o.Totals.WastedCost-10) > 1e-9 || o.Totals.ObservedSec != 70 {
		t.Fatalf("a day later: %+v", o)
	}
}

func TestHistory(t *testing.T) {
	c, h := setup(t, "")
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
	c, h := setup(t, "")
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
	_, h := setup(t, "")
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

func basic(password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("anyone:"+password))
}

// idleFor feeds one busy and one idle GPU for d, one sample every 10 s.
func idleFor(t *testing.T, c *clock, h http.Handler, node string, d time.Duration) {
	t.Helper()
	send(t, h, node, 90, 0)
	for range int(d / (10 * time.Second)) {
		c.advance(10 * time.Second)
		send(t, h, node, 90, 0)
	}
}

func TestPersistence(t *testing.T) {
	c := newClock()
	path := filepath.Join(t.TempDir(), "a b?#%.db") // characters that need escaping
	s := open(t, path, c)
	h := Handler(s, "")
	idleFor(t, c, h, "a", 2*time.Minute) // idle from 60 s: 60 s counted
	before := get[api.Overview](t, h, "/v1/overview").Totals
	points := len(get[api.History](t, h, "/v1/history").Points)
	if before.WastedCost != 60 || before.ObservedSec != 120 || points != 13 {
		t.Fatalf("before: %+v, %d points", before, points)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}

	c.advance(20 * time.Second) // shorter than offlineAfter, and still a gap
	h = Handler(open(t, path, c), "")
	send(t, h, "a", 90, 0)
	after := get[api.Overview](t, h, "/v1/overview").Totals
	if after.WastedCost != 60 || after.IdleKWh != before.IdleKWh || after.ObservedSec != 120 {
		t.Fatalf("after restart: %+v", after)
	}
	if p := get[api.History](t, h, "/v1/history").Points; len(p) != points+1 {
		t.Fatalf("history after restart: %d", len(p))
	}
}

func TestParallelNodesObservedOnce(t *testing.T) {
	c, h := setup(t, "")
	for range 7 {
		send(t, h, "a", 90)
		c.advance(5 * time.Second)
		send(t, h, "b", 90)
		c.advance(5 * time.Second)
	}
	// a covers 0-60 s and b 5-65 s.
	if got := get[api.Overview](t, h, "/v1/overview").Totals.ObservedSec; got != 65 {
		t.Fatalf("observed %d s", got)
	}
}

func TestRetention(t *testing.T) {
	c := newClock()
	s := open(t, filepath.Join(t.TempDir(), "test.db"), c)
	h := Handler(s, "")
	rows := func(table string) (n int) {
		if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	idleFor(t, c, h, "old", 2*time.Minute)

	c.advance(29 * 24 * time.Hour)
	if o := get[api.Overview](t, h, "/v1/overview").Totals; o.WastedCost != 60 {
		t.Fatalf("day 29: %+v", o)
	}
	if p := get[api.History](t, h, "/v1/history?minutes=43200").Points; len(p) == 0 {
		t.Fatal("day 29: no history")
	}

	c.advance(2 * 24 * time.Hour)
	if o := get[api.Overview](t, h, "/v1/overview").Totals; o.WastedCost != 0 || o.ObservedSec != 0 {
		t.Fatalf("day 31: %+v", o)
	}
	send(t, h, "new", 90) // a write prunes the database
	if p, u, f := rows("points"), rows("usage"), rows("fleet"); p != 1 || u != 0 || f != 0 {
		t.Fatalf("rows kept: %d points, %d usage, %d fleet", p, u, f)
	}
}

func TestHistoryDownsampled(t *testing.T) {
	c, h := setup(t, "")
	for range 8640 { // one day
		send(t, h, "a", 40)
		c.advance(10 * time.Second)
	}
	p := get[api.History](t, h, "/v1/history?minutes=43200").Points
	if len(p) == 0 || len(p) > maxPoints+1 || p[0].AvgUtilPct != 40 {
		t.Fatalf("30 days: %d points", len(p))
	}
	p = get[api.History](t, h, "/v1/history?minutes=1440").Points
	if len(p) < maxPoints-1 || len(p) > maxPoints+1 || !p[0].Time.Before(p[1].Time) {
		t.Fatalf("1 day: %d points", len(p))
	}
}

func TestReport(t *testing.T) {
	c, h := setup(t, "")
	const evil = `<script>alert("x")</script>`
	name, err := json.Marshal(evil)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"node":` + string(name) + `,"gpus":[{"index":0,"name":"<img src=x>","utilPct":0,"powerW":360}]}`
	for range 13 { // 120 s, of which 60 s idle
		if w := do(h, "POST", "/v1/samples", body, ""); w.Code != 204 {
			t.Fatalf("POST: %d %s", w.Code, w.Body)
		}
		c.advance(10 * time.Second)
	}
	w := do(h, "GET", "/v1/report?days=1", "", "")
	page := w.Body.String()
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") ||
		w.Header().Get("Content-Disposition") != `attachment; filename="somniwatt-report-2026-01-01.html"` {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	if strings.Contains(page, "<script") || strings.Contains(page, "<img") || !strings.Contains(page, "&lt;script&gt;") {
		t.Fatal("names from agents are not escaped")
	}
	for _, want := range []string{
		"31 December 2025 12:00 UTC to 1 January 2026 12:02 UTC",
		"0.0 hours (0.1 % of the period)",
		"<td>Nodes</td><td>1</td>",
		"<td>GPUs</td><td>1</td>",
		"(50.0 %)",
		"<td>60.00 EUR</td>",
		"<td>0.01 kWh</td>",
		"<td>3600.00 EUR</td>",
		"below 5 % for 1m0s",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("report lacks %q", want)
		}
	}
	if w := do(h, "GET", "/v1/report", "", ""); !strings.Contains(w.Body.String(), "14 days requested") {
		t.Errorf("default days: %d", w.Code)
	}
	for _, q := range []string{"0", "31", "x"} {
		if w := do(h, "GET", "/v1/report?days="+q, "", ""); w.Code != 400 {
			t.Errorf("days=%s: %d", q, w.Code)
		}
	}
}

func TestEmptyReport(t *testing.T) {
	_, h := setup(t, "")
	if w := do(h, "GET", "/v1/report", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "No GPU was observed") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
