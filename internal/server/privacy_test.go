package server

// Tests of SomniWatt's promises: nothing private is kept or shown, the agent
// sends GPU counters only, and nothing is done to a machine that may not be.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
	"github.com/hanibkt/somniwatt/internal/slurm"
	"github.com/hanibkt/somniwatt/internal/tlscert"
)

// privLog collects the log. It is safe for concurrent writes.
type privLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *privLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *privLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func privCapture(t *testing.T) *privLog {
	l, old := &privLog{}, log.Writer()
	log.SetOutput(l)
	t.Cleanup(func() { log.SetOutput(old) })
	return l
}

// privScontrol puts a fake scontrol first in PATH, so that the real client and
// parser run. Files in the returned folder steer it.
func privScontrol(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
d=$(dirname "$0")
echo "$*" >>"$d/calls"
if [ -f "$d/fail-$1" ]; then
	cat "$d/fail-$1"; cat "$d/fail-$1" >&2; exit 1
fi
if [ "$2" = node ] && [ -f "$d/node" ]; then cat "$d/node"; exit 0; fi
[ "$1" != show ] || cat "$d/jobs" 2>/dev/null
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "scontrol"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin")
	return dir
}

func privWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func privUpdates(t *testing.T, dir string) (out []string) {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(dir, "calls"))
	for line := range strings.Lines(string(data)) {
		if strings.HasPrefix(line, "update ") {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

// privJob is one line of "scontrol show job -d -o", full of private text.
func privJob(id, name, account, state, node, gres string) string {
	return "JobId=" + id + " JobName=" + name + " UserId=CANARYuser(1001) GroupId=CANARYgroup(1001) MCS_label=N/A" +
		" Priority=1 Nice=0 Account=" + account + " QOS=normal JobState=" + state + " Reason=None Comment=CANARYcomment" +
		" StartTime=2026-01-01T11:00:00 EndTime=Unknown NodeList=" + node +
		"   Nodes=" + node + " CPU_IDs=0-3 Mem=4000 GRES=" + gres +
		" Command=/home/CANARYuser/CANARYscript.sh --key=CANARYarg WorkDir=/home/CANARYuser/CANARYdir" +
		" StdErr=/home/CANARYuser/CANARY.err StdOut=/home/CANARYuser/CANARY.out\n"
}

// privFleet is a store with the node "busy" working and node idle long enough
// to be at level deep.
func privFleet(t *testing.T, client slurm.Client, idle string) (*clock, *Store, http.Handler) {
	t.Helper()
	c := newClock()
	s := open(t, filepath.Join(t.TempDir(), "p.db"), c)
	s.Slurm, s.AllowActions, s.SleepAfter = client, true, time.Minute
	h := Handler(s, "")
	for range 13 {
		send(t, h, "busy", 90)
		send(t, h, idle, 0)
		c.advance(10 * time.Second)
	}
	return c, s, h
}

func privAct(h http.Handler, body string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/v1/actions", strings.NewReader(body))
	req.Header.Set("X-SomniWatt-Action", "1")
	for k, v := range header {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func privBody(node, kind string) string {
	b, _ := json.Marshal(api.ActionRequest{Node: node, Kind: kind})
	return string(b)
}

// privSlurm counts what reaches Slurm.
type privSlurm struct {
	mu            sync.Mutex
	jobs          []api.Job
	jobsErr, fail error
	calls         []string
	onJobs        func()
	onPower       func()
}

func (f *privSlurm) Jobs(context.Context) ([]api.Job, error) {
	f.mu.Lock()
	jobs, err, hook := f.jobs, f.jobsErr, f.onJobs
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return jobs, err
}

func (f *privSlurm) power(call string) error {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	hook, err := f.onPower, f.fail
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return err
}

func (f *privSlurm) Sleep(_ context.Context, n string) error { return f.power("sleep " + n) }
func (f *privSlurm) Wake(_ context.Context, n string) error  { return f.power("wake " + n) }

// 1. Nothing private from Slurm or an agent is shown, logged or stored.
func TestPrivacyNothingLeaks(t *testing.T) {
	logs := privCapture(t)
	dir := privScontrol(t)
	jobs := privJob("77", "CANARYjob", "vision", "RUNNING", "busy", "gpu:a100:1(IDX:0)") +
		// A job name posing as fields must not become a team.
		privJob("78", "x Account=CANARYfake", "vision", "RUNNING", "busy", "gpu:1(IDX:0)") +
		privJob("79", "y JobState=RUNNING CANARYname", "vision", "PENDING", "busy", "gpu:1(IDX:0)")
	privWrite(t, filepath.Join(dir, "jobs"), jobs)

	c := newClock()
	db := filepath.Join(t.TempDir(), "p.db")
	s := open(t, db, c)
	s.Slurm, s.AllowActions, s.SleepAfter = slurm.New(), true, time.Minute
	h := Handler(s, "")
	if err := s.ReadJobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	// Extra fields, as a changed or hostile agent could send, are dropped.
	extra := `{"node":"idle","user":"CANARYagentuser","processes":[{"name":"CANARYproc","cmd":"CANARYcmd"}],` +
		`"gpus":[{"index":0,"utilPct":0,"process":"CANARYgpuproc","memTotalMiB":10}]}`
	for range 70 {
		if err := s.ReadJobs(context.Background()); err != nil {
			t.Fatal(err)
		}
		send(t, h, "busy", 90)
		if w := do(h, "POST", "/v1/samples", extra, ""); w.Code != 204 {
			t.Fatal(w.Code, w.Body)
		}
		c.advance(10 * time.Second)
	}
	read := func() {
		for _, p := range []string{"/v1/overview", "/v1/history", "/v1/recommendations", "/v1/savings",
			"/v1/teams", "/v1/actions", "/v1/report", "/"} {
			w := do(h, "GET", p, "", "")
			seen.WriteString(w.Body.String())
		}
	}
	read()
	// Slurm fails and prints private text, on actions and on reading jobs.
	privWrite(t, filepath.Join(dir, "node"), "NodeName=idle CPUAlloc=0 State=IDLE Comment=CANARYcomment")
	privWrite(t, filepath.Join(dir, "fail-update"), "CANARYupdateerror")
	w := privAct(h, privBody("idle", "sleep"), nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"failed"`) {
		t.Fatalf("failed sleep: %d %s", w.Code, w.Body)
	}
	seen.WriteString(w.Body.String())
	privWrite(t, filepath.Join(dir, "fail-show"), "CANARYshowerror")
	seen.WriteString(privAct(h, privBody("idle", "sleep"), nil).Body.String())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.WatchJobs(ctx)
	if !strings.Contains(logs.String(), "slurm:") {
		t.Fatal("the Slurm failure was not logged; the log check proves nothing")
	}
	read()
	seen.WriteString(logs.String())
	if !strings.Contains(seen.String(), "vision") {
		t.Fatal("team missing: the job was not read")
	}
	if i := strings.Index(seen.String(), "CANARY"); i >= 0 {
		t.Errorf("leak in an answer or log: %q", seen.String()[i:min(i+80, seen.Len())])
	}

	scan := func() {
		found := false
		for _, suffix := range []string{"", "-wal", "-shm"} {
			data, err := os.ReadFile(db + suffix)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			found = found || bytes.Contains(data, []byte("vision"))
			if bytes.Contains(data, []byte("CANARY")) {
				t.Errorf("leak in the database file %q", suffix)
			}
		}
		if !found {
			t.Fatal("team not in the database files: the scan proves nothing")
		}
	}
	scan()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	scan()
}

// 2. What an agent can send, field by field.
func TestPrivacyAgentFields(t *testing.T) {
	tags := func(v any) (out []string) {
		rt := reflect.TypeOf(v)
		for i := range rt.NumField() {
			name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
			out = append(out, name)
		}
		return out
	}
	if got, want := tags(api.Report{}), []string{"node", "time", "gpus"}; !slices.Equal(got, want) {
		t.Errorf("report fields: %v", got)
	}
	want := []string{"index", "uuid", "name", "utilPct", "memUsedMiB", "memTotalMiB", "tempC", "powerW", "powerLimitW"}
	if got := tags(api.GPU{}); !slices.Equal(got, want) {
		t.Errorf("GPU fields: %v", got)
	}
}

// The NVML reader is not built on every machine, so its source is checked:
// no call outside this list, hence no process list and no memory contents.
func TestPrivacyNVMLCalls(t *testing.T) {
	allowed := map[string]bool{"Init": true, "Shutdown": true, "ErrorString": true, "DeviceGetCount": true,
		"DeviceGetHandleByIndex": true, "GetUtilizationRates": true, "GetMemoryInfo": true, "GetUUID": true,
		"GetName": true, "GetTemperature": true, "GetPowerUsage": true, "GetPowerManagementLimit": true}
	files, err := filepath.Glob("../gpu/*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no GPU sources", err)
	}
	for _, path := range files {
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range f.Imports {
			p, _ := strconv.Unquote(im.Path.Value)
			if p == "os" || p == "os/exec" || p == "io/fs" || p == "syscall" || p == "unsafe" {
				t.Errorf("%s imports %s", path, p)
			}
		}
		if !strings.HasSuffix(path, "nvml.go") {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && (x.Name == "d" || x.Name == "nvml") &&
				!allowed[sel.Sel.Name] && sel.Sel.Name != "SUCCESS" && sel.Sel.Name != "Return" &&
				sel.Sel.Name != "TEMPERATURE_GPU" {
				t.Errorf("new NVML use: %s.%s", x.Name, sel.Sel.Name)
			}
			return true
		})
	}
}

// 3. Refusals never reach Slurm.
func TestPrivacyActionRefusals(t *testing.T) {
	fake := &privSlurm{}
	c, s, open := privFleet(t, fake, "idle")
	h := Handler(s, "secret")
	sleep := privBody("idle", "sleep")
	auth := map[string]string{"Authorization": "Bearer secret"}
	refuse := func(name string, h http.Handler, body string, header map[string]string, code int) {
		t.Helper()
		if w := privAct(h, body, header); w.Code != code {
			t.Errorf("%s: %d %s, want %d", name, w.Code, w.Body, code)
		}
		if len(fake.calls) != 0 {
			t.Fatalf("%s reached Slurm: %v", name, fake.calls)
		}
	}
	with := func(k, v string) map[string]string { return map[string]string{"Authorization": "Bearer secret", k: v} }

	refuse("no token", h, sleep, nil, 401)
	refuse("wrong token", h, sleep, map[string]string{"Authorization": "Bearer nope"}, 401)
	refuse("wrong password", h, sleep, map[string]string{"Authorization": basic("nope")}, 401)
	refuse("cross-site", h, sleep, with("Sec-Fetch-Site", "cross-site"), 403)
	refuse("same-site", h, sleep, with("Sec-Fetch-Site", "same-site"), 403)
	refuse("cross-site with password", h, sleep,
		map[string]string{"Authorization": basic("secret"), "Sec-Fetch-Site": "cross-site"}, 401)
	refuse("no header", h, sleep, with("X-SomniWatt-Action", ""), 403)
	refuse("no header with password", h, sleep,
		map[string]string{"Authorization": basic("secret"), "X-SomniWatt-Action": ""}, 401)
	s.AllowActions = false
	refuse("actions off", h, sleep, auth, 409)
	s.AllowActions = true
	refuse("unknown node", h, privBody("nope", "sleep"), auth, 409)
	refuse("unknown wake", h, privBody("nope", "wake"), auth, 409)
	refuse("working node", h, privBody("busy", "sleep"), auth, 409)
	refuse("bad kind", h, privBody("idle", "reboot"), auth, 409)
	refuse("not JSON", h, "x", auth, 400)
	refuse("huge node name", h, privBody(strings.Repeat("a", 4096), "sleep"), auth, 400)
	for _, name := range []string{"ALL", "idle,busy", "idle busy", "idle;reboot", "$(reboot)", "-a", "idle\nbusy", "../x", "i[0-9]", ""} {
		refuse("hostile name "+name, h, privBody(name, "sleep"), auth, 409)
	}
	fake.jobsErr = errors.New("down")
	refuse("Slurm down", h, sleep, auth, 409)
	fake.jobsErr = nil
	fake.jobs = []api.Job{{ID: "1", GPUs: []api.GPURef{{Node: "IDLE.example.com", Index: 0}}}}
	refuse("job on node", h, sleep, auth, 409)
	fake.jobs = nil

	send(t, open, "warm", 0) // just stopped, not yet long enough
	refuse("idle too briefly", h, privBody("warm", "sleep"), auth, 409)

	send(t, open, "ramp", 10, 10, 10, 10)
	c.advance(10 * time.Second)
	send(t, open, "busy", 90)
	send(t, open, "idle", 0)
	send(t, open, "ramp", 100, 100, 100, 100)
	refuse("load rising", h, sleep, auth, 409)

	c.advance(time.Minute)
	send(t, open, "busy", 90)
	refuse("offline node", h, sleep, auth, 409)
}

func TestPrivacyActionRepeatedAndFailed(t *testing.T) {
	privCapture(t)
	fake := &privSlurm{fail: errors.New("scontrol failed: exit code 1")}
	_, s, h := privFleet(t, fake, "idle")
	w := privAct(h, privBody("idle", "sleep"), nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"failed"`) || s.asleep["idle"] {
		t.Fatalf("failure: %d %s", w.Code, w.Body)
	}
	fake.fail = nil
	if w := privAct(h, privBody("idle", "sleep"), nil); !strings.Contains(w.Body.String(), `"sent"`) {
		t.Fatalf("sleep: %d %s", w.Code, w.Body)
	}
	for range 3 {
		if w := privAct(h, privBody("idle", "sleep"), nil); w.Code != 409 {
			t.Errorf("repeat: %d", w.Code)
		}
	}
	if len(fake.calls) != 2 {
		t.Errorf("calls: %v", fake.calls)
	}
}

// Names from agents never become part of an scontrol command.
func TestPrivacyHostileNodesRealClient(t *testing.T) {
	privCapture(t)
	for _, name := range []string{"ALL", "all.lan", "a,b", "a b", "a;reboot", "-h", "gpu[1-9]", "a\nb", "State=DOWN"} {
		dir := privScontrol(t)
		_, _, h := privFleet(t, slurm.New(), name)
		w := privAct(h, privBody(name, "sleep"), nil)
		if got := privUpdates(t, dir); len(got) != 0 {
			t.Errorf("%q: scontrol %v (%d %s)", name, got, w.Code, w.Body)
		}
	}
}

// 4. Names are escaped in the report and the dashboard writes no raw HTML.
func TestPrivacyInjection(t *testing.T) {
	const node, gpu, team = `<script>alert(1)</script>`, `"><img src=x onerror=alert(2)>`, `<svg/onload=alert(3)>`
	c := newClock()
	s := open(t, filepath.Join(t.TempDir(), "p.db"), c)
	s.Slurm = &privSlurm{jobs: []api.Job{{ID: "1", Team: team, GPUs: []api.GPURef{{Node: shortName(node), Index: 0}}}}}
	s.Carbon = &api.Carbon{GPerKWh: 1, Source: node}
	h := Handler(s, "")
	body, _ := json.Marshal(api.Report{Node: node, GPUs: []api.GPU{{Name: gpu, PowerW: 1}}})
	for range 70 {
		if err := s.ReadJobs(context.Background()); err != nil {
			t.Fatal(err)
		}
		do(h, "POST", "/v1/samples", string(body), "")
		c.advance(10 * time.Second)
	}
	w := do(h, "GET", "/v1/report", "", "")
	page := w.Body.String()
	for _, raw := range []string{"<script", "<img", "<svg"} {
		if strings.Contains(page, raw) {
			t.Errorf("report holds raw %s", raw)
		}
	}
	if !strings.Contains(page, "&lt;svg") || !strings.Contains(page, "&lt;script") {
		t.Fatal("names missing from the report: nothing was tested")
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP %q", csp)
	}
	for _, p := range []string{"/v1/overview", "/v1/recommendations", "/v1/teams"} {
		w := do(h, "GET", p, "", "")
		if strings.Contains(w.Body.String(), "<") || w.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s: unescaped or not JSON", p)
		}
	}
	unsafe := regexp.MustCompile(`dangerouslySetInnerHTML|innerHTML|insertAdjacentHTML|document\.write|\beval\(`)
	for _, dir := range []string{"app", "components", "lib"} {
		err := filepath.WalkDir("../../web/"+dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if m := unsafe.Find(data); m != nil {
				t.Errorf("%s: %s", path, m)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Every route registered in http.go needs the token, also ones added later.
func TestPrivacyEveryRouteNeedsToken(t *testing.T) {
	src, err := os.ReadFile("http.go")
	if err != nil {
		t.Fatal(err)
	}
	routes := regexp.MustCompile(`mux\.Handle(?:Func)?\("(\w+) ([^"]+)"`).FindAllStringSubmatch(string(src), -1)
	if len(routes) < 10 {
		t.Fatalf("only %d routes found", len(routes))
	}
	_, h := setup(t, "secret")
	for _, r := range routes {
		method, path := r[1], regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(r[2], "x")
		t.Log(method, path)
		for _, auth := range []string{"", "Bearer wrong", "Bearer ", basic(""), basic("wrong")} {
			w := do(h, method, path, "{}", auth)
			if w.Code != 401 || strings.Contains(w.Body.String(), "secret") {
				t.Errorf("%s %s %q: %d %s", method, path, auth, w.Code, w.Body)
			}
		}
	}
}

// 5. The token stays out of the log and the database; the TLS key is private.
func TestPrivacySecrets(t *testing.T) {
	const tok = "CANARYtoken0123456789"
	logs := privCapture(t)
	c := newClock()
	db := filepath.Join(t.TempDir(), "p.db")
	s := open(t, db, c)
	h := Handler(s, tok)
	do(h, "POST", "/v1/samples", `{"node":"a","gpus":[{"index":0}]}`, "Bearer "+tok)
	do(h, "GET", "/v1/overview", "", basic(tok))
	do(h, "GET", "/v1/overview", "", "Bearer "+tok+"x")
	s.db.Close() // force the error paths that log
	for _, p := range []string{"/v1/overview", "/v1/report", "/v1/teams"} {
		if w := do(h, "GET", p, "", "Bearer "+tok); w.Code != 500 || strings.Contains(w.Body.String(), "p.db") {
			t.Errorf("%s: %d %s", p, w.Code, w.Body)
		}
	}
	do(h, "POST", "/v1/samples", `{"node":"a","gpus":[{"index":0}]}`, "Bearer "+tok)
	if logs.String() == "" || strings.Contains(logs.String(), "CANARY") {
		t.Errorf("log: %q", logs.String())
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		data, _ := os.ReadFile(db + suffix)
		if bytes.Contains(data, []byte("CANARY")) {
			t.Error("token in the database")
		}
	}

	dir := t.TempDir()
	privWrite(t, filepath.Join(dir, "server.key"), "old")
	if err := os.Chmod(filepath.Join(dir, "server.key"), 0o666); err != nil {
		t.Fatal(err)
	}
	if _, err := tlscert.Create(dir, []string{"localhost"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "server.key"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key: %v %v", info.Mode(), err)
	}
}

// Known bugs.

func TestPrivacyConcurrentActions(t *testing.T) {
	fake := &privSlurm{}
	_, _, h := privFleet(t, fake, "idle")
	var arrived sync.WaitGroup
	arrived.Add(8)
	release := make(chan struct{})
	fake.onPower = func() { <-release }
	for range 8 {
		go func() {
			defer arrived.Done()
			privAct(h, privBody("idle", "sleep"), nil)
		}()
	}
	time.Sleep(time.Second)
	close(release)
	arrived.Wait()
	if len(fake.calls) != 1 {
		t.Errorf("%d calls to Slurm, want 1", len(fake.calls))
	}
}

func TestPrivacyStaleJobsOverwrite(t *testing.T) {
	fake := &privSlurm{}
	_, s, _ := privFleet(t, fake, "idle")
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan error)
	fake.onJobs = func() { close(started); <-release }
	go func() { done <- s.ReadJobs(context.Background()) }() // the background reading, no jobs yet
	<-started
	fake.mu.Lock()
	fake.onJobs = nil
	fake.jobs = []api.Job{{ID: "1", GPUs: []api.GPURef{{Node: "idle", Index: 0}}}}
	fake.mu.Unlock()
	if err := s.ReadJobs(context.Background()); err != nil { // the reading of Act
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := s.allow(api.ActionRequest{Node: "idle", Kind: api.ActionSleep}); err != errHasJob {
		t.Errorf("allow = %v, want %v", err, errHasJob)
	}
}

func TestPrivacyJobsNotSeen(t *testing.T) {
	privCapture(t)
	for name, line := range map[string]string{
		"CPU only":    privJob("1", "a", "t", "RUNNING", "idle", ""),
		"suspended":   privJob("1", "a", "t", "SUSPENDED", "idle", "gpu:1(IDX:0)"),
		"configuring": privJob("1", "a", "t", "CONFIGURING", "idle", "gpu:1(IDX:0)"),
		"hidden name": privJob("1", "a Account=x", "t", "RUNNING", "idle", "gpu:1(IDX:0)"),
	} {
		dir := privScontrol(t)
		privWrite(t, filepath.Join(dir, "jobs"), line)
		_, _, h := privFleet(t, slurm.New(), "idle")
		if w := privAct(h, privBody("idle", "sleep"), nil); w.Code != 409 {
			t.Errorf("%s: %d, scontrol %v", name, w.Code, privUpdates(t, dir))
		}
	}
}

func TestPrivacyNameCollision(t *testing.T) {
	dir := privScontrol(t)
	_, _, h := privFleet(t, slurm.New(), "BUSY.other")
	privAct(h, privBody("BUSY.other", "sleep"), nil)
	if got := privUpdates(t, dir); len(got) != 0 {
		t.Errorf("the working node %q got: %v", "busy", got)
	}
}

func TestPrivacyCommandForAll(t *testing.T) {
	_, _, h := privFleet(t, &privSlurm{}, "ALL")
	for _, r := range get[api.Recommendations](t, h, "/v1/recommendations").Items {
		if strings.Contains(strings.ToUpper(r.Command), "NODENAME=ALL ") {
			t.Errorf("command: %s", r.Command)
		}
	}
}

func TestPrivacyOversizedAction(t *testing.T) {
	fake := &privSlurm{}
	_, _, h := privFleet(t, fake, "idle")
	w := privAct(h, privBody("idle", "sleep")+strings.Repeat(" ", 1<<20)+"{}", nil)
	if w.Code < 400 || len(fake.calls) != 0 {
		t.Errorf("accepted: %d %v", w.Code, fake.calls)
	}
}

func TestPrivacyDatabaseMode(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	c := newClock()
	db := filepath.Join(t.TempDir(), "p.db")
	h := Handler(open(t, db, c), "")
	send(t, h, "a", 1)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(db + suffix)
		if err == nil && info.Mode().Perm()&0o077 != 0 {
			t.Errorf("p.db%s: %v", suffix, info.Mode().Perm())
		}
	}
}
