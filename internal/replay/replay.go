// Package replay answers "what if idle nodes had slept" from what really happened.
package replay

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

// Span is a time during which no GPU of a node did any work.
type Span struct {
	Node       string
	Start, End time.Time
	GPUs       int
	AvgW       float64 // GPU power of the node over the span
	Resumed    bool    // work came back at End; false if still idle or no longer observed
}

// Policy is one way of putting nodes to sleep.
type Policy struct {
	Name       string
	SleepAfter time.Duration
	WarmNodes  int
}

// Policies are cautious, balanced and maximum, in that order.
var Policies = []Policy{
	{"cautious", 60 * time.Minute, 2},
	{"balanced", 30 * time.Minute, 1},
	{"maximum", 10 * time.Minute, 0},
}

// Run replays one policy. gPerKWh may be 0.
func Run(spans []Span, p Policy, wake time.Duration, price, gPerKWh float64) api.Scenario {
	wake = max(wake, 0)
	p.SleepAfter = max(p.SleepAfter, 0)
	p.WarmNodes = max(p.WarmNodes, 0)
	res := api.Scenario{Name: p.Name, SleepAfterMin: int(p.SleepAfter / time.Minute), WarmNodes: p.WarmNodes}

	sleeps, covered, delayed := simulate(spans, p, wake)
	res.Sleeps, res.Covered, res.Delayed = len(sleeps), covered, delayed
	if delayed > 0 {
		res.LongestWaitSec = int64(math.Ceil(wake.Seconds()))
	}
	for _, s := range sleeps {
		d := s.End.Sub(s.from)
		if s.Resumed { // waking up takes time that is not saved
			d = max(d-wake, 0)
		}
		res.FreedGPUHours += d.Hours() * float64(s.GPUs)
		res.KWh += d.Hours() * s.AvgW / 1000
	}
	res.Value = res.FreedGPUHours * clean(price)
	res.CO2Kg = res.KWh * clean(gPerKWh) / 1000
	return res
}

// Flex is the power reached in 9 of 10 of the observed hours. observed holds the start of each
// hour with data; warm nodes and time before sleepAfter do not count.
func Flex(spans []Span, observed []time.Time, p Policy) (typicalW float64) {
	hours := make([]time.Time, len(observed))
	for i, h := range observed {
		hours[i] = h.Truncate(time.Hour)
	}
	slices.SortFunc(hours, time.Time.Compare)
	hours = slices.CompactFunc(hours, time.Time.Equal)
	if len(hours) < 24 {
		return 0
	}

	p.SleepAfter = max(p.SleepAfter, 0)
	p.WarmNodes = max(p.WarmNodes, 0)
	sleeps, _, _ := simulate(spans, p, 0)

	type step struct {
		t time.Time
		w float64 // change in sleeping power
		n int     // change in sleeping nodes
	}
	steps := make([]step, 0, 2*len(sleeps))
	for _, s := range sleeps {
		steps = append(steps, step{s.from, s.AvgW, 1}, step{s.End, -s.AvgW, -1})
	}
	slices.SortStableFunc(steps, func(a, b step) int { return a.t.Compare(b.t) })
	// Running totals: watts after each step and watt-seconds up to it.
	watts, energy := make([]float64, len(steps)), make([]float64, len(steps))
	w, e, n := 0.0, 0.0, 0
	for i, s := range steps {
		if i > 0 {
			e += w * s.t.Sub(steps[i-1].t).Seconds()
		}
		w, n = w+s.w, n+s.n
		if n == 0 {
			w = 0 // drop rounding leftovers
		}
		watts[i], energy[i] = w, e
	}
	until := func(t time.Time) float64 {
		i, _ := slices.BinarySearchFunc(steps, t, func(s step, t time.Time) int { return s.t.Compare(t) })
		if i == 0 {
			return 0
		}
		return energy[i-1] + watts[i-1]*t.Sub(steps[i-1].t).Seconds()
	}

	avg := make([]float64, len(hours))
	for i, h := range hours {
		avg[i] = max(until(h.Add(time.Hour))-until(h), 0) / 3600
	}
	slices.Sort(avg)
	return avg[len(avg)/10]
}

// sleep is a span whose node slept from `from` until the span ended.
type sleep struct {
	Span
	from time.Time
}

const (
	gone = iota // not started yet, or over
	awake
	asleep
)

// simulate walks through time once. It is the sleep rule shared by Run and Flex.
//
// A node that sleeps stays asleep until its span ends. When a warm node goes busy
// and the reserve is short, no other node is woken: counting such wake-ups as free
// would promise more than we can show.
func simulate(input []Span, p Policy, wake time.Duration) (sleeps []sleep, covered, delayed int) {
	// Oldest first, ties by name backwards: nodes then fall asleep in slice order,
	// and among equally recent nodes the first names stay awake.
	spans := valid(input)
	slices.SortFunc(spans, func(a, b Span) int {
		return cmp.Or(a.Start.Compare(b.Start), strings.Compare(b.Node, a.Node))
	})
	byEnd := make([]int, len(spans))
	for i := range byEnd {
		byEnd[i] = i
	}
	slices.SortFunc(byEnd, func(a, b int) int {
		return cmp.Or(spans[a].End.Compare(spans[b].End), strings.Compare(spans[a].Node, spans[b].Node))
	})

	state := make([]uint8, len(spans))
	from := make([]time.Time, len(spans))
	res := newReserve(spans, state, wake)
	started, ended, oldest, idle := 0, 0, 0, 0
	due := 0 // first span not yet old enough to sleep

	for ended < len(spans) {
		// The next moment something can change.
		now := spans[byEnd[ended]].End
		if started < len(spans) && spans[started].Start.Before(now) {
			now = spans[started].Start
		}
		if due < len(spans) {
			if t := spans[due].Start.Add(p.SleepAfter); t.Before(now) {
				now = t
			}
		}

		// Ends first: a node going busy now cannot cover anyone.
		first := ended
		for ; ended < len(spans) && !spans[byEnd[ended]].End.After(now); ended++ {
			i := byEnd[ended]
			if state[i] == awake {
				idle--
				state[i] = gone
			}
		}
		for _, i := range byEnd[first:ended] {
			if state[i] != asleep {
				continue
			}
			state[i] = gone
			sleeps = append(sleeps, sleep{spans[i], from[i]})
			if !spans[i].Resumed {
				continue
			}
			if res.cover(spans[i].GPUs, now) {
				covered++
			} else {
				delayed++
			}
		}
		for ; started < len(spans) && !spans[started].Start.After(now); started++ {
			state[started] = awake
			idle++
			res.add(started)
		}
		for due < len(spans) && !spans[due].Start.Add(p.SleepAfter).After(now) {
			due++
		}
		// The oldest nodes sleep; the WarmNodes most recently idle never do.
		for ; idle > p.WarmNodes && oldest < due; oldest++ {
			if state[oldest] == awake {
				state[oldest], from[oldest] = asleep, now
				idle--
			}
		}
	}
	return sleeps, covered, delayed
}

// valid drops spans that make no sense, so bad data can only lower the result.
// Of two overlapping spans of one node, only the first is kept.
func valid(input []Span) []Span {
	spans := make([]Span, 0, len(input))
	for _, s := range input {
		if s.GPUs > 0 && s.End.After(s.Start) {
			s.AvgW = clean(s.AvgW)
			spans = append(spans, s)
		}
	}
	slices.SortFunc(spans, func(a, b Span) int {
		return cmp.Or(strings.Compare(a.Node, b.Node), a.Start.Compare(b.Start), a.End.Compare(b.End),
			cmp.Compare(a.GPUs, b.GPUs), cmp.Compare(a.AvgW, b.AvgW), compareBool(a.Resumed, b.Resumed))
	})
	n := 0
	for _, s := range spans {
		if n == 0 || spans[n-1].Node != s.Node || !s.Start.Before(spans[n-1].End) {
			spans[n] = s
			n++
		}
	}
	return spans[:n]
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// clean turns NaN, infinite and negative numbers into 0.
func clean(x float64) float64 {
	if x > 0 && !math.IsInf(x, 1) {
		return x
	}
	return 0
}
