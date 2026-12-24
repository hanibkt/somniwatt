package replay

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// sp is a span given in minutes from t0.
func sp(node string, from, to, gpus int, w float64, resumed bool) Span {
	return Span{node, t0.Add(time.Duration(from) * time.Minute), t0.Add(time.Duration(to) * time.Minute), gpus, w, resumed}
}

func TestRun(t *testing.T) {
	const wake = 6 * time.Minute
	p := func(after, warm int) Policy { return Policy{"x", time.Duration(after) * time.Minute, warm} }
	tests := []struct {
		name                     string
		spans                    []Span
		p                        Policy
		hours, kwh               float64
		sleeps, covered, delayed int
	}{
		// Sleeps from 30 to 126: 96 min, minus 6 to wake = 1.5 h.
		{"return waits", []Span{sp("a", 0, 126, 4, 200, true)}, p(30, 0), 6, 0.3, 1, 0, 1},
		{"still idle", []Span{sp("a", 0, 90, 4, 200, false)}, p(30, 0), 4, 0.2, 1, 0, 0},
		{"too short", []Span{sp("a", 0, 30, 4, 200, true)}, p(30, 0), 0, 0, 0, 0, 0},
		{"wake longer than sleep", []Span{sp("a", 0, 33, 4, 200, true)}, p(30, 0), 0, 0, 1, 0, 1},
		{"only one node stays warm", []Span{sp("a", 0, 600, 4, 200, false)}, p(30, 1), 0, 0, 0, 0, 0},
		// b is more recent, so a sleeps 30..90 and b covers it.
		{"warm node covers", []Span{sp("a", 0, 96, 4, 100, true), sp("b", 10, 200, 4, 100, false)}, p(30, 1), 4, 0.1, 1, 1, 0},
		{"warm node too small", []Span{sp("a", 0, 96, 4, 100, true), sp("b", 10, 200, 2, 100, false)}, p(30, 1), 4, 0.1, 1, 0, 1},
		// Tie: a stays awake, b sleeps.
		{"tie by name", []Span{sp("b", 0, 90, 2, 100, false), sp("a", 0, 200, 1, 100, false)}, p(30, 1), 2, 0.1, 1, 0, 0},
		// c covers a at 96; 4 min later it cannot cover b; 7 min later it can cover d.
		{"cover cooldown", []Span{sp("a", 0, 96, 1, 0, true), sp("b", 0, 100, 1, 0, true), sp("d", 0, 107, 1, 0, true),
			sp("c", 10, 200, 1, 0, false)}, p(30, 1), 1 + 64.0/60 + 71.0/60, 0, 3, 2, 1},
		// a goes busy at 40: b stays asleep, nobody is woken.
		{"reserve short", []Span{sp("a", 10, 40, 1, 0, true), sp("b", 0, 96, 1, 0, false)}, p(30, 1), 1.1, 0, 1, 0, 0},
		{"bad input", []Span{sp("a", 60, 0, 4, 100, true), sp("b", 0, 90, 0, 100, true), sp("c", 0, 90, -2, 100, true)}, p(30, 0), 0, 0, 0, 0, 0},
		{"overlap and NaN", []Span{sp("a", 0, 90, 1, math.NaN(), false), sp("a", 10, 500, 8, 900, false)}, p(30, 0), 1, 0, 1, 0, 0},
	}
	for _, tt := range tests {
		got := Run(tt.spans, tt.p, wake, 2, 500)
		wait := int64(0)
		if tt.delayed > 0 {
			wait = 360
		}
		if !near(got.FreedGPUHours, tt.hours) || !near(got.Value, 2*tt.hours) || !near(got.KWh, tt.kwh) || !near(got.CO2Kg, tt.kwh/2) ||
			got.Sleeps != tt.sleeps || got.Covered != tt.covered || got.Delayed != tt.delayed || got.LongestWaitSec != wait {
			t.Errorf("%s: got %+v", tt.name, got)
		}
	}
	got := Run([]Span{sp("a", 0, 90, 1, math.Inf(1), false)}, p(30, 0), -time.Hour, math.NaN(), -1)
	if got.Value != 0 || got.KWh != 0 || got.CO2Kg != 0 || !near(got.FreedGPUHours, 1) {
		t.Errorf("bad numbers: %+v", got)
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestFlex(t *testing.T) {
	var hours []time.Time
	for i := range 30 {
		hours = append(hours, t0.Add(time.Duration(i)*time.Hour))
	}
	p := Policy{"x", 30 * time.Minute, 0}
	all := []Span{sp("a", -60, 30*60, 4, 1000, false)}
	tests := []struct {
		name  string
		spans []Span
		hours []time.Time
		want  float64
	}{
		{"always asleep", all, hours, 1000},
		{"too few hours", all, hours[:23], 0},
		{"repeated hours do not count", all, append(hours[:23:23], hours[:23]...), 0},
		// Asleep 00:30 to 27:00: three hours at 0, then hour 0 at half.
		{"10th percentile", []Span{sp("a", 0, 27*60, 4, 1000, false)}, hours, 500},
		{"mostly awake", []Span{sp("a", 0, 20*60, 4, 1000, false)}, hours, 0},
		{"two nodes", append([]Span{sp("b", -60, 30*60, 1, 250, false)}, all...), hours, 1250},
	}
	for _, tt := range tests {
		if got := Flex(tt.spans, tt.hours, p); !near(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

// random makes back to back spans on each node.
func random(r *rand.Rand, nodes, perNode int) []Span {
	var out []Span
	for n := range nodes {
		at := r.IntN(100)
		for range perNode {
			end := at + 1 + r.IntN(120)
			out = append(out, sp(fmt.Sprintf("n%04d", n), at, end, 1+r.IntN(8), float64(r.IntN(2000)), r.IntN(3) > 0))
			at = end + r.IntN(60)
		}
	}
	return out
}

func TestInvariants(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		spans := random(r, 1+r.IntN(8), 1+r.IntN(10))
		idle, returns := 0.0, 0
		var hours []time.Time
		for _, s := range spans {
			idle += s.End.Sub(s.Start).Hours() * float64(s.GPUs)
			if s.Resumed {
				returns++
			}
		}
		for i := range 30 {
			hours = append(hours, t0.Add(time.Duration(i)*time.Hour))
		}
		shuffled := append([]Span(nil), spans...)
		r.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })

		p := Policy{"x", time.Duration(r.IntN(60)) * time.Minute, 0}
		var prev api.Scenario
		prevFlex := math.Inf(1)
		for warm := range 5 {
			p.WarmNodes = warm
			got := Run(spans, p, 5*time.Minute, 1, 100)
			if got != Run(shuffled, p, 5*time.Minute, 1, 100) {
				t.Fatal("order of input changed the result")
			}
			if got.FreedGPUHours < 0 || got.FreedGPUHours > idle+1e-9 || got.Covered+got.Delayed > returns {
				t.Fatalf("impossible result %+v (idle %v, returns %d)", got, idle, returns)
			}
			if warm > 0 && got.FreedGPUHours > prev.FreedGPUHours+1e-9 {
				t.Fatalf("%d warm nodes freed more: %v > %v", warm, got.FreedGPUHours, prev.FreedGPUHours)
			}
			flex := Flex(spans, hours, p)
			if flex < 0 || flex > prevFlex+1e-6 {
				t.Fatalf("flex %v after %v", flex, prevFlex)
			}
			prev, prevFlex = got, flex
		}
	}
}

func BenchmarkRun100k(b *testing.B) {
	spans := random(rand.New(rand.NewPCG(1, 2)), 1000, 100)
	for b.Loop() {
		Run(spans, Policies[1], 5*time.Minute, 2.5, 400)
	}
}

func BenchmarkFlex100k(b *testing.B) {
	spans := random(rand.New(rand.NewPCG(1, 2)), 1000, 100)
	var hours []time.Time
	for i := range 720 {
		hours = append(hours, t0.Add(time.Duration(i)*time.Hour))
	}
	for b.Loop() {
		Flex(spans, hours, Policies[1])
	}
}
