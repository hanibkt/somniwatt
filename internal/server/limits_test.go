package server

// Limits and correctness of the numbers and texts a customer sees.

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

type limSlurm struct{ jobs []api.Job }

func (f limSlurm) Jobs(context.Context) ([]api.Job, error) { return f.jobs, nil }
func (limSlurm) Sleep(context.Context, string) error       { return nil }
func (limSlurm) Wake(context.Context, string) error        { return nil }

var limStart = time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)

// limOptions are the server's default flags, with a price of 2.5 USD.
func limOptions() Options {
	return Options{IdleAfter: 10 * time.Minute, HourlyPrice: 2.5, Currency: "USD", WarmNodes: 1,
		SleepAfter: 30 * time.Minute, WakeTime: 5 * time.Minute}
}

func limOpen(t *testing.T, path string, o Options, c *clock) *Store {
	t.Helper()
	s, err := Open(path, o, c.now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func limStore(t *testing.T, o Options) (*clock, *Store) {
	t.Helper()
	c := &clock{limStart}
	return c, limOpen(t, filepath.Join(t.TempDir(), "lim.db"), o, c)
}

// limAdd sends one report: a busy GPU draws 300 W, an idle one 60 W.
func limAdd(t *testing.T, s *Store, node string, utils ...float64) {
	t.Helper()
	r := api.Report{Node: node}
	for i, u := range utils {
		w := 60.0
		if u >= 5 {
			w = 300
		}
		r.GPUs = append(r.GPUs, api.GPU{Index: i, UtilPct: u, MemTotalMiB: 80 << 10, PowerW: w})
	}
	if err := s.Add(r); err != nil {
		t.Fatal(err)
	}
}

// limFeed sends the same report every 30 s for d, starting after one step.
func limFeed(t *testing.T, c *clock, s *Store, d time.Duration, node string, utils ...float64) {
	t.Helper()
	for range int(d / (30 * time.Second)) {
		c.advance(30 * time.Second)
		limAdd(t, s, node, utils...)
	}
}

func limNear(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6*max(1, math.Abs(want)) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

// --- 1. End to end ---

type limSpan struct {
	node        string
	gpus        int
	start, end  int // seconds after limStart
	resumed     bool
	asleepSince int
}

type limResult struct {
	freedS, kWh              float64
	sleeps, covered, delayed int
}

// limBrute steps through time and applies the sleep rule. Idle nodes draw 60 W a GPU.
func limBrute(spans []limSpan, sleepAfter, warm, wake, until int) limResult {
	var res limResult
	spans = slices.Clone(spans)
	for i := range spans {
		spans[i].asleepSince = -1
	}
	used := map[string]int{} // when a node last took over work
	for now := 0; now <= until; now += 30 {
		for _, s := range spans {
			if s.end != now || s.asleepSince < 0 {
				continue
			}
			d := now - s.asleepSince
			if s.resumed {
				d = max(d-wake, 0)
			}
			res.sleeps++
			res.freedS += float64(d * s.gpus)
			res.kWh += float64(d*s.gpus) * 60 / 3600 / 1000
			if !s.resumed {
				continue
			}
			found := false
			for _, o := range spans {
				last, was := used[o.node]
				if o.start <= now && o.end > now && o.asleepSince < 0 && o.gpus >= s.gpus && (!was || now-last > wake) {
					used[o.node], found = now, true
					break
				}
			}
			if found {
				res.covered++
			} else {
				res.delayed++
			}
		}
		for {
			awake, pick := 0, -1
			for i, s := range spans {
				if s.start > now || s.end <= now || s.asleepSince >= 0 {
					continue
				}
				awake++
				if now-s.start >= sleepAfter && (pick < 0 || s.start < spans[pick].start ||
					s.start == spans[pick].start && s.node > spans[pick].node) {
					pick = i
				}
			}
			if awake <= warm || pick < 0 {
				break
			}
			spans[pick].asleepSince = now
		}
	}
	return res
}

func TestLimitsEndToEnd(t *testing.T) {
	o := limOptions()
	o.Carbon = &api.Carbon{GPerKWh: 400, Source: "test"}
	o.Slurm = limSlurm{[]api.Job{
		{ID: "1", Team: "vision", GPUs: []api.GPURef{{Node: "c", Index: 0}}},
		{ID: "2", Team: "nlp", GPUs: []api.GPURef{{Node: "c", Index: 1}}},
	}}
	c, s := limStore(t, o)

	// Two days. a works 08-18 h, b works 10-12 h, c has one GPU always busy and one never.
	const day, total = 24 * 3600, 48 * 3600
	busy := func(sec, from, to int) float64 {
		if h := sec % day / 3600; sec < total && h >= from && h < to {
			return 90
		}
		return 0
	}
	for sec := 0; sec <= total; sec += 30 {
		c.t = limStart.Add(time.Duration(sec) * time.Second)
		if sec%60 == 0 {
			if err := s.ReadJobs(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		a, b := busy(sec, 8, 18), busy(sec, 10, 12)
		limAdd(t, s, "a", a, a, a, a)
		limAdd(t, s, "b", b, b, b, b)
		limAdd(t, s, "c", 90, 0)
	}

	h := func(x int) int { return x * 3600 }
	spans := []limSpan{
		{node: "a", gpus: 4, start: 0, end: h(8), resumed: true},
		{node: "a", gpus: 4, start: h(18), end: h(32), resumed: true},
		{node: "a", gpus: 4, start: h(42), end: h(48)},
		{node: "b", gpus: 4, start: 0, end: h(10), resumed: true},
		{node: "b", gpus: 4, start: h(12), end: h(34), resumed: true},
		{node: "b", gpus: 4, start: h(36), end: h(48)},
	}

	// Idle time starts 10 min after each stop: 4x3 stretches on a and b, one on c.
	idleH := 4*28.0 + 4*44 + 48 - (4*3*600+4*3*600+600)/3600.0
	ov, err := s.Overview()
	if err != nil {
		t.Fatal(err)
	}
	tot := ov.Totals
	limNear(t, "wasted", tot.WastedCost, idleH*2.5)
	limNear(t, "idle kWh", tot.IdleKWh, idleH*0.060)
	limNear(t, "CO2", ov.Carbon.IdleKg, idleH*0.060*0.4)
	limNear(t, "observed", float64(tot.ObservedSec), total)
	if tot.GPUs != 10 || tot.Idle != 9 || tot.Busy != 1 || tot.IdleCostPerHour != 22.5 {
		t.Errorf("totals: %+v", tot)
	}
	// b has been idle longest and is beyond the one warm node. In 16 of 48 hours nothing slept.
	if ov.Flex.NowW != 240 || ov.Flex.TypicalW != 0 || ov.Flex.Hours != 48 {
		t.Errorf("flex: %+v", ov.Flex)
	}

	sv, err := s.Savings(14)
	if err != nil {
		t.Fatal(err)
	}
	if sv.Returns != 4 || sv.ObservedSec != total {
		t.Errorf("savings: %d returns, %d s", sv.Returns, sv.ObservedSec)
	}
	// By hand, in GPU hours: cautious keeps both nodes warm; balanced 4x(9.5+16+6) less two wake-ups.
	hand := []float64{0, 4*31.5 - 8*5.0/60, 4 * (72 - 80.0/60)}
	for i, p := range []struct{ after, warm int }{{3600, 2}, {1800, 1}, {600, 0}} {
		got, want := sv.Scenarios[i], limBrute(spans, p.after, p.warm, 300, total)
		limNear(t, got.Name+" brute v hand", want.freedS/3600, hand[i])
		limNear(t, got.Name+" freed", got.FreedGPUHours, want.freedS/3600)
		limNear(t, got.Name+" kWh", got.KWh, want.kWh)
		limNear(t, got.Name+" value", got.Value, want.freedS/3600*2.5)
		limNear(t, got.Name+" CO2", got.CO2Kg, want.kWh*0.4)
		if got.Sleeps != want.sleeps || got.Covered != want.covered || got.Delayed != want.delayed {
			t.Errorf("%s: %+v, want %+v", got.Name, got, want)
		}
	}

	teams, err := s.Teams(30)
	if err != nil {
		t.Fatal(err)
	}
	if len(teams.Items) != 2 || teams.Items[0].Team != "nlp" || teams.Items[1].Team != "vision" {
		t.Fatalf("teams: %+v", teams)
	}
	limNear(t, "nlp held", teams.Items[0].GPUHours, 48)
	limNear(t, "nlp idle", teams.Items[0].IdleGPUHours, 48-600/3600.0)
	limNear(t, "nlp cost", teams.Items[0].IdleCost, (48-600/3600.0)*2.5)
	limNear(t, "vision held", teams.Items[1].GPUHours, 48)
	limNear(t, "vision idle", teams.Items[1].IdleGPUHours, 0)

	w := do(Handler(s, ""), "GET", "/v1/report?days=2", "", "")
	page := w.Body.String()
	for _, want := range []string{
		"48.0 hours (100.0 % of the period)",
		"<td>Nodes</td><td>3</td>", "<td>GPUs</td><td>10</td>",
		fmt.Sprintf("%.1f of 480.0 observed GPU hours", idleH),
		fmt.Sprintf("<td>%.2f USD</td>", idleH*2.5),
		fmt.Sprintf("<td>%.2f kWh</td>", idleH*0.060),
		fmt.Sprintf("<td>%.1f kg, at 400 g per kWh", idleH*0.060*0.4),
		fmt.Sprintf("<td>balanced</td><td>30 min</td><td>1</td><td>%.1f</td><td>%.2f</td>", hand[1], hand[1]*2.5),
		"<td>2 of 4, 5 min at most</td>", "<td>0 of 4</td>",
		"<td>nlp</td><td>48.0</td><td>47.8</td><td>119.58</td>",
		"<td>0 W, last 14 days</td>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("report lacks %q", want)
		}
	}
}

// --- 2. Rests ---

type limRest struct {
	start, end, gpus int
	resumed          bool
}

// limRests lists the stored rests, in seconds after limStart.
func limRests(t *testing.T, s *Store) []limRest {
	t.Helper()
	spans, err := s.rests(limStart.Add(-60 * 24 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var out []limRest
	for _, sp := range spans {
		out = append(out, limRest{int(sp.Start.Sub(limStart) / time.Second), int(sp.End.Sub(limStart) / time.Second), sp.GPUs, sp.Resumed})
	}
	return out
}

func TestLimitsRestBlink(t *testing.T) {
	c, s := limStore(t, limOptions())
	limAdd(t, s, "a", 0)
	for range 12 { // one busy sample every 9 min 30 s
		limFeed(t, c, s, 9*time.Minute, "a", 0)
		limFeed(t, c, s, 30*time.Second, "a", 90)
	}
	if r := limRests(t, s); len(r) != 0 {
		t.Errorf("short gaps between blinks became rests: %v", r)
	}
}

func TestLimitsRestGaps(t *testing.T) {
	for name, gap := range map[string]time.Duration{"offline": 20 * time.Minute, "restart": 20 * time.Second} {
		t.Run(name, func(t *testing.T) {
			c := &clock{limStart}
			path := filepath.Join(t.TempDir(), "lim.db")
			s := limOpen(t, path, limOptions(), c)
			limAdd(t, s, "a", 0)
			limFeed(t, c, s, 40*time.Minute, "a", 0)
			if name == "restart" {
				s.Close()
				c.advance(gap)
				s = limOpen(t, path, limOptions(), c)
			} else {
				c.advance(gap)
			}
			limAdd(t, s, "a", 0)
			limFeed(t, c, s, 40*time.Minute, "a", 0)
			back := 2400 + int(gap/time.Second)
			want := []limRest{{0, 2400, 1, false}, {back, back + 2400, 1, false}}
			if r := limRests(t, s); !slices.Equal(r, want) {
				t.Errorf("rests %v, want %v", r, want)
			}
			sv, err := s.Savings(1)
			if err != nil || sv.Returns != 0 || sv.ObservedSec != 4800 {
				t.Fatalf("%+v %v", sv, err)
			}
			limNear(t, "maximum", sv.Scenarios[2].FreedGPUHours, 2*30.0/60)
		})
	}
}

func TestLimitsRestGPUAdded(t *testing.T) {
	c, s := limStore(t, limOptions())
	limAdd(t, s, "a", 0)
	limFeed(t, c, s, 40*time.Minute, "a", 0)
	limFeed(t, c, s, 40*time.Minute, "a", 0, 0)
	sv, err := s.Savings(1)
	if err != nil {
		t.Fatal(err)
	}
	if sv.Returns != 0 {
		t.Errorf("returns %d with no work at all: %v", sv.Returns, limRests(t, s))
	}
}

func TestLimitsRestGPULost(t *testing.T) {
	c, s := limStore(t, limOptions())
	limAdd(t, s, "a", 0, 100)
	limFeed(t, c, s, 2*time.Hour, "a", 0, 100)
	limFeed(t, c, s, 20*time.Minute, "a", 0) // GPU 1 fell off the bus
	for _, r := range limRests(t, s) {
		if r.start < 7200 {
			t.Errorf("rest %v covers time during which GPU 1 ran at 100 %%", r)
		}
	}
	sv, err := s.Savings(1)
	if err != nil {
		t.Fatal(err)
	}
	if got := sv.Scenarios[2].FreedGPUHours; got > 20.0/60 {
		t.Errorf("maximum frees %.2f GPU hours, at most 0.33 were possible", got)
	}
}

func TestLimitsRestDaysEdge(t *testing.T) {
	c, s := limStore(t, limOptions())
	limAdd(t, s, "a", 0)
	limFeed(t, c, s, 26*time.Hour, "a", 0)
	sv, err := s.Savings(1)
	if err != nil {
		t.Fatal(err)
	}
	limNear(t, "?days=1 freed", sv.Scenarios[2].FreedGPUHours, 24-10.0/60)
	limNear(t, "?days=1 kWh", sv.Scenarios[2].KWh, (24-10.0/60)*0.060)
	limNear(t, "?days=1 observed", float64(sv.ObservedSec), 24*3600+30) // hourly rows
	if sv, err = s.Savings(2); err != nil {
		t.Fatal(err)
	}
	limNear(t, "?days=2 freed", sv.Scenarios[2].FreedGPUHours, 26-10.0/60)

	// The same rest 29 days and 2 hours later: only what is younger than 30 days counts.
	c.advance(30*24*time.Hour - 4*time.Hour) // now = start + 30 d + 22 h
	if sv, err = s.Savings(30); err != nil {
		t.Fatal(err)
	}
	limNear(t, "30 day edge freed", sv.Scenarios[2].FreedGPUHours, 4-10.0/60)
	c.advance(5 * time.Hour)
	if sv, err = s.Savings(30); err != nil {
		t.Fatal(err)
	}
	limNear(t, "after the edge", sv.Scenarios[2].FreedGPUHours, 0)
}

// The server runs on time.Now, whose monotonic reading keeps gaps positive while
// it runs. A restart after the clock was set back is the case that reaches it.
func TestLimitsClockSetBackRestart(t *testing.T) {
	c := &clock{limStart}
	path := filepath.Join(t.TempDir(), "lim.db")
	s := limOpen(t, path, limOptions(), c)
	limAdd(t, s, "a", 0)
	limFeed(t, c, s, 2*time.Hour, "a", 0)
	s.Close()
	c.advance(-time.Hour)
	s = limOpen(t, path, limOptions(), c)
	limAdd(t, s, "a", 0)
	limFeed(t, c, s, time.Hour, "a", 0)
	sv, err := s.Savings(1)
	if err != nil {
		t.Fatal(err)
	}
	if got := sv.Scenarios[2].FreedGPUHours; got > 2 {
		t.Errorf("one GPU over two wall-clock hours freed %.2f GPU hours: %v", got, limRests(t, s))
	}
}

func TestLimitsClockStepsBackRunning(t *testing.T) {
	c, s := limStore(t, limOptions())
	limAdd(t, s, "a", 0)
	limFeed(t, c, s, time.Hour, "a", 0)
	c.advance(-30 * time.Minute)
	limAdd(t, s, "a", 0)
	o, err := s.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if o.Totals.ObservedSec < 3600 {
		t.Errorf("observed fell to %d s after the clock stepped back", o.Totals.ObservedSec)
	}
}

// --- 3. Rush ---

// limFleet is 5 nodes of 4 GPUs; busy[i] GPUs of node i work at 100 %.
func limFleet(t *testing.T, s *Store, busy [5]int) {
	t.Helper()
	for i, n := range busy {
		u := [4]float64{}
		for g := range n {
			u[g] = 100
		}
		limAdd(t, s, fmt.Sprintf("n%d", i+1), u[:]...)
	}
}

func limRun(t *testing.T, c *clock, s *Store, d time.Duration, busy [5]int) {
	t.Helper()
	for range int(d / (30 * time.Second)) {
		c.advance(30 * time.Second)
		limFleet(t, s, busy)
	}
}

func limTypes(r api.Recommendations) (out []string) {
	for _, i := range r.Items {
		out = append(out, i.Type)
	}
	return out
}

func TestLimitsRush(t *testing.T) {
	c, s := limStore(t, limOptions())
	limFleet(t, s, [5]int{2})
	limRun(t, c, s, time.Hour, [5]int{2}) // 10 %
	if got := limTypes(s.Recommendations()); !slices.Contains(got, api.RecNodeSleep) {
		t.Fatalf("before the rush: %v", got)
	}
	// The first machine filling up is only 10 points; from the second it is a rush.
	for step, busy := range [][5]int{{4}, {4, 4}, {4, 4, 4}, {4, 4, 4, 4}, {4, 4, 4, 4, 4}} {
		c.advance(12 * time.Second)
		limFleet(t, s, busy)
		if step == 0 {
			continue
		}
		r := s.Recommendations()
		if got := limTypes(r); len(got) == 0 || got[0] != api.RecKeepAwake ||
			slices.ContainsFunc(got, func(x string) bool {
				return x == api.RecNodeSleep || x == api.RecOnlyNode || x == api.RecPlaceHere
			}) {
			t.Errorf("busy %v: %v", busy, got)
		}
		o, err := s.Overview()
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range o.Nodes {
			if n.Level == api.LevelDeep || n.Level == api.LevelLight {
				t.Errorf("busy %v: %s is %s", busy, n.Name, n.Level)
			}
		}
	}
}

func TestLimitsSlowRiseAndFall(t *testing.T) {
	c, s := limStore(t, limOptions())
	limFleet(t, s, [5]int{2})
	limRun(t, c, s, time.Hour, [5]int{2})
	check := func(busy [5]int) {
		t.Helper()
		// One more GPU every 3 min is under 15 points in 5 min.
		limRun(t, c, s, 3*time.Minute, busy)
		if got := limTypes(s.Recommendations()); slices.Contains(got, api.RecKeepAwake) {
			t.Errorf("busy %v: %v", busy, got)
		}
	}
	busy := [5]int{2}
	for g := 2; g < 20; g++ {
		busy[g/4]++
		check(busy)
	}
	if got := limTypes(s.Recommendations()); len(got) != 0 {
		t.Errorf("full load: %v", got)
	}
	for g := 19; g >= 0; g-- {
		busy[g/4]--
		check(busy)
	}
	limRun(t, c, s, 90*time.Minute, busy)
	got := limTypes(s.Recommendations())
	if !slices.Equal(got, []string{api.RecNodeSleep, api.RecNodeSleep, api.RecNodeSleep, api.RecNodeSleep}) {
		t.Errorf("all idle: %v", got)
	}
}

// --- 4. Limits ---

func TestLimitsThousandNodes(t *testing.T) {
	o := limOptions()
	o.IdleAfter = 0
	var jobs []api.Job
	for gpu := 0; gpu < 8000; {
		j := api.Job{ID: fmt.Sprint(100000 + len(jobs)), Team: fmt.Sprintf("team-%02d", len(jobs)%20)}
		size := 1
		if len(jobs) < 3000 {
			size = 2
		}
		for range size {
			j.GPUs = append(j.GPUs, api.GPURef{Node: fmt.Sprintf("gpu-node-%04d", gpu/8), Index: gpu % 8})
			gpu++
		}
		jobs = append(jobs, j)
	}
	o.Slurm = limSlurm{jobs}
	c, s := limStore(t, o)
	if len(jobs) != 5000 {
		t.Fatal(len(jobs))
	}
	timed := func(what string, f func()) {
		start := time.Now()
		f()
		t.Logf("%s: %v", what, time.Since(start).Round(100*time.Microsecond))
	}
	add := func(i int) { limAdd(t, s, fmt.Sprintf("gpu-node-%04d", i), 0, 0, 0, 0, 0, 0, 0, 0) }
	timed("read 5000 jobs", func() {
		if err := s.ReadJobs(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
	timed("first report from 1000 nodes", func() {
		for i := range 1000 {
			add(i)
		}
	})
	c.advance(5 * time.Second)
	timed("100 more reports at 1000 nodes (a 5 s interval sends 200 a second)", func() {
		for i := range 100 {
			add(i)
		}
	})
	w := do(Handler(s, ""), "POST", "/v1/samples", `{"node":"one-more","gpus":[{"index":0}]}`, "")
	if w.Code != 503 || !strings.Contains(w.Body.String(), "too many nodes") {
		t.Errorf("node 1001: %d %s", w.Code, w.Body)
	}
	timed("overview, 1000 nodes", func() {
		ov, err := s.Overview()
		if err != nil || ov.Totals.GPUs != 8000 {
			t.Fatal(ov.Totals, err)
		}
	})
	timed("recommendations, 5000 jobs", func() {
		if r := s.Recommendations(); len(r.Items) != 8 {
			t.Errorf("%d items", len(r.Items))
		}
	})
}

// TestLimitsMonthOfData fills 30 days of rows for 100 nodes of 8 GPUs.
func TestLimitsMonthOfData(t *testing.T) {
	c := &clock{limStart}
	path := filepath.Join(t.TempDir(), "lim.db")
	s := limOpen(t, path, limOptions(), c)
	from := limStart.Unix()
	c.advance(30 * 24 * time.Hour)
	exec := func(q string, args ...any) {
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	const seq = `WITH RECURSIVE h(h) AS (SELECT 0 UNION ALL SELECT h+1 FROM h WHERE h < 719),
		n(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM n WHERE n < 99),
		g(g) AS (SELECT 0 UNION ALL SELECT g+1 FROM g WHERE g < 7),
		p(p) AS (SELECT 0 UNION ALL SELECT p+1 FROM p WHERE p < 259199) `
	exec(seq+`INSERT INTO usage SELECT ?+h*3600, printf('gpu-node-%03d', n), printf('GPU-%08x-1111-2222-3333-%012x', n, g),
		g, 'NVIDIA H100 80GB HBM3', 3600, 180000.5, 1200.5, 0.0203 FROM h, n, g`, from)
	exec(seq+`INSERT INTO fleet SELECT ?+h*3600, 3600, 960000, 16 FROM h`, from)
	exec(seq+`INSERT INTO points SELECT (?+p*10), (?+p*10)*1000000000, 51.234, 123456.7, 266 FROM p`, from, from)
	exec(seq+`, t(t) AS (SELECT 0 UNION ALL SELECT t+1 FROM t WHERE t < 19)
		INSERT INTO teams SELECT ?+h*3600, printf('team-%02d', t), 144000, 48000 FROM h, t`, from)
	// Three rests a node a day.
	exec(seq+`INSERT INTO rests SELECT printf('gpu-node-%03d', n), ?+h*28800+n*60, ?+h*28800+n*60+7200, 8, 0.96, 1
		FROM h, n WHERE h < 90`, from, from)

	timed := func(what string, f func() error) {
		start := time.Now()
		if err := f(); err != nil {
			t.Fatal(what, err)
		}
		t.Logf("%s: %v", what, time.Since(start).Round(100*time.Microsecond))
	}
	h := Handler(s, "")
	page := func(p string) func() error {
		return func() error {
			if w := do(h, "GET", p, "", ""); w.Code != 200 {
				return sql.ErrNoRows
			}
			return nil
		}
	}
	timed("overview, first (computes flex, holds the lock)", page("/v1/overview"))
	timed("overview, flex cached", page("/v1/overview"))
	timed("savings, 30 days", page("/v1/savings?days=30"))
	timed("teams", page("/v1/teams"))
	timed("history, 30 days", page("/v1/history?minutes=43200"))
	timed("report, 30 days", page("/v1/report?days=30"))
	exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("database, 30 days, 100 nodes x 8 GPUs: %.0f MB", float64(st.Size())/1e6)
}

// --- 5. Advice texts ---

func limPrint(t *testing.T, title string, r api.Recommendations) {
	t.Helper()
	t.Log("== " + title)
	for _, i := range r.Items {
		t.Logf("[%s] %s | %s | DO: %s | CAUTION: %s | CMD: %s | %.2f", i.Type, i.Title, i.Reason, i.Do, i.Caution, i.Command, i.EstSavingPerHour)
	}
	// One node is never both to be switched off and to receive work.
	off := map[string]bool{}
	for _, i := range r.Items {
		if i.Type == api.RecNodeSleep || i.Type == api.RecOnlyNode {
			off[i.Node] = true
		}
	}
	for _, i := range r.Items {
		if (i.Type == api.RecPlaceHere || i.Type == api.RecUnload) && off[i.Node] {
			t.Errorf("%s: %s is to be switched off and also %s", title, i.Node, i.Type)
		}
	}
}

// limMixed: a partly idle job, a job across a node that goes offline, a loaded
// but idle GPU, a shared busy GPU and two idle nodes, with host names in full.
func limMixed(t *testing.T) *Store {
	o := limOptions()
	o.Slurm = limSlurm{[]api.Job{
		{ID: "4211", Team: "vision", GPUs: []api.GPURef{{Node: "gpu-01", Index: 0}, {Node: "gpu-01", Index: 1}}},
		{ID: "4300", Team: "nlp", GPUs: []api.GPURef{{Node: "gpu-02", Index: 0}, {Node: "gpu-02", Index: 1}, {Node: "gpu-03", Index: 0}, {Node: "gpu-03", Index: 1}}},
	}}
	c, s := limStore(t, o)
	gpu := func(i int, util float64, mem uint64) api.GPU {
		return api.GPU{Index: i, UtilPct: util, MemUsedMiB: mem, MemTotalMiB: 80 << 10, PowerW: 70}
	}
	nodes := map[string][]api.GPU{
		"gpu-01.lab.example": {gpu(0, 95, 70000), gpu(1, 0, 60000), gpu(2, 40, 20000), gpu(3, 0, 30000)},
		"gpu-02.lab.example": {gpu(0, 0, 40000), gpu(1, 0, 40000)},
		"gpu-03.lab.example": {gpu(0, 99, 70000), gpu(1, 99, 70000)},
		"gpu-04.lab.example": {gpu(0, 0, 0), gpu(1, 0, 0)},
		"gpu-05.lab.example": {gpu(0, 0, 0), gpu(1, 0, 0)},
	}
	send := func() {
		for name, gpus := range nodes {
			if err := s.Add(api.Report{Node: name, GPUs: gpus}); err != nil {
				t.Fatal(err)
			}
		}
	}
	send()
	for i := range 90 {
		c.advance(30 * time.Second)
		if i == 80 {
			delete(nodes, "gpu-03.lab.example") // goes offline
		}
		send()
	}
	if err := s.ReadJobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLimitsAdviceTexts(t *testing.T) {
	limPrint(t, "mixed fleet", limMixed(t).Recommendations())
	for _, n := range []int{1, 3} {
		c, s := limStore(t, limOptions())
		for i := range 121 {
			for j := range n {
				limAdd(t, s, fmt.Sprintf("gpu-%d", j+1), 0, 0, 0, 0)
			}
			if i < 120 {
				c.advance(30 * time.Second)
			}
		}
		limPrint(t, fmt.Sprintf("%d nodes, all idle for 1 h", n), s.Recommendations())
	}
	c, s := limStore(t, limOptions())
	for i := range 91 {
		limAdd(t, s, "busy", 90)
		if err := s.Add(api.Report{Node: "spare", GPUs: []api.GPU{{MemUsedMiB: 40 << 10, MemTotalMiB: 80 << 10, PowerW: 90}}}); err != nil {
			t.Fatal(err)
		}
		if i < 90 {
			c.advance(30 * time.Second)
		}
	}
	limPrint(t, "spare node with a model still loaded", s.Recommendations())
}

func TestLimitsReadyNodeIsFree(t *testing.T) {
	o := limOptions()
	o.Slurm = limSlurm{[]api.Job{{ID: "1", GPUs: []api.GPURef{{Node: "a", Index: 0}}}}}
	c, s := limStore(t, o)
	for range 121 {
		c.advance(30 * time.Second)
		limAdd(t, s, "a", 0)
		limAdd(t, s, "b", 0)
		if err := s.ReadJobs(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for _, i := range s.Recommendations().Items {
		if i.Node == "b" && i.Type == api.RecNodeSleep {
			t.Errorf("no machine would be left for the next job: %s", i.Title)
		}
	}
}

func TestLimitsCommandUsesSlurmName(t *testing.T) {
	for _, i := range limMixed(t).Recommendations().Items {
		if i.Type == api.RecNodeSleep && strings.Contains(i.Command, ".lab.example") {
			t.Errorf("command %q", i.Command)
		}
	}
}

// A node that an idle job holds cannot sleep, so its time is not promised as freed.
func TestLimitsJobTimeIsNotFreed(t *testing.T) {
	o := limOptions()
	o.Slurm = limSlurm{[]api.Job{{ID: "1", GPUs: []api.GPURef{{Node: "a", Index: 0}}}}}
	c, s := limStore(t, o)
	for range 241 {
		c.advance(30 * time.Second)
		if err := s.ReadJobs(context.Background()); err != nil {
			t.Fatal(err)
		}
		limAdd(t, s, "a", 0)
	}
	sv, err := s.Savings(1)
	if err != nil {
		t.Fatal(err)
	}
	if got := sv.Scenarios[2].FreedGPUHours; got != 0 {
		t.Errorf("%.2f GPU hours freed on a node that a job held", got)
	}
}
