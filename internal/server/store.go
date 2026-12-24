// Package server keeps recent samples in memory and serves the HTTP API.
package server

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hanibkt/somniwatt/internal/advisor"
	"github.com/hanibkt/somniwatt/internal/api"
)

const (
	offlineAfter = 30 * time.Second
	retention    = 24 * time.Hour
	pointStep    = 10 * time.Second // at most one history point per step
	maxNodes     = 1000
)

var errTooManyNodes = errors.New("too many nodes")

type gpuState struct {
	api.GPU
	belowSince time.Time // zero while busy
}

type utilSample struct {
	at  time.Time
	sum float64
	n   int
}

type nodeState struct {
	seen   time.Time
	gpus   []gpuState
	recent []utilSample // the last advisor.RiseWindow
}

// waste is what idle GPUs cost during one minute.
type waste struct {
	minute   time.Time
	usd, kwh float64
}

// Store is the server's memory. It is safe for concurrent use.
type Store struct {
	mu        sync.Mutex
	now       func() time.Time
	start     time.Time
	idleAfter time.Duration
	hourlyUSD float64
	nodes     map[string]*nodeState
	points    []api.Point
	wasted    []waste
}

// NewStore makes an empty store. now is the clock; agent clocks are not trusted.
func NewStore(idleAfter time.Duration, hourlyUSD float64, now func() time.Time) *Store {
	return &Store{
		now:       now,
		start:     now(),
		idleAfter: idleAfter,
		hourlyUSD: hourlyUSD,
		nodes:     map[string]*nodeState{},
	}
}

func key(g api.GPU) string {
	if g.UUID != "" {
		return g.UUID
	}
	return strconv.Itoa(g.Index)
}

// Add records a validated report.
func (s *Store) Add(r api.Report) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.prune(now)

	n := s.nodes[r.Node]
	if n == nil {
		if len(s.nodes) >= maxNodes {
			return errTooManyNodes
		}
		n = &nodeState{}
		s.nodes[r.Node] = n
	}

	// Time between two samples counts only if the node stayed online.
	gap := now.Sub(n.seen)
	observed := !n.seen.IsZero() && gap <= offlineAfter
	before := map[string]time.Time{}
	if observed {
		s.accumulate(n, now, gap)
		for _, g := range n.gpus {
			before[key(g.GPU)] = g.belowSince
		}
	}

	gpus := make([]gpuState, len(r.GPUs))
	sum := 0.0
	for i, g := range r.GPUs {
		gpus[i] = gpuState{GPU: g}
		sum += g.UtilPct
		if g.UtilPct < advisor.BusyUtilPct {
			gpus[i].belowSince = now
			if t := before[key(g)]; !t.IsZero() {
				gpus[i].belowSince = t
			}
		}
	}
	slices.SortFunc(gpus, func(a, b gpuState) int { return a.Index - b.Index })
	n.gpus, n.seen = gpus, now

	if !observed {
		n.recent = nil
	}
	n.recent = append(n.recent, utilSample{now, sum, len(gpus)})
	old := 0
	for now.Sub(n.recent[old].at) > advisor.RiseWindow {
		old++
	}
	n.recent = n.recent[old:]

	s.addPoint(now)
	return nil
}

// accumulate adds the cost of the GPUs that were idle at the node's last sample.
func (s *Store) accumulate(n *nodeState, now time.Time, gap time.Duration) {
	var usd, kwh float64
	for _, g := range n.gpus {
		if advisor.State(g.UtilPct, g.belowSince, n.seen, s.idleAfter) == api.StateIdle {
			usd += gap.Hours() * s.hourlyUSD
			kwh += gap.Hours() * g.PowerW / 1000
		}
	}
	minute := now.Truncate(time.Minute)
	if last := len(s.wasted) - 1; last >= 0 && s.wasted[last].minute.Equal(minute) {
		s.wasted[last].usd += usd
		s.wasted[last].kwh += kwh
		return
	}
	s.wasted = append(s.wasted, waste{minute, usd, kwh})
}

// prune drops everything older than the retention time.
func (s *Store) prune(now time.Time) {
	limit := now.Add(-retention)
	i := 0
	for i < len(s.points) && s.points[i].Time.Before(limit) {
		i++
	}
	s.points = s.points[i:]
	i = 0
	for i < len(s.wasted) && s.wasted[i].minute.Before(limit) {
		i++
	}
	s.wasted = s.wasted[i:]
	for name, n := range s.nodes {
		if n.seen.Before(limit) {
			delete(s.nodes, name)
		}
	}
}

func (s *Store) addPoint(now time.Time) {
	p := api.Point{Time: now.UTC()}
	util, count := 0.0, 0
	for _, n := range s.nodes {
		if now.Sub(n.seen) > offlineAfter {
			continue
		}
		for _, g := range n.gpus {
			util += g.UtilPct
			count++
			p.PowerW += g.PowerW
			if advisor.State(g.UtilPct, g.belowSince, now, s.idleAfter) == api.StateIdle {
				p.IdleGPUs++
			}
		}
	}
	if count > 0 {
		p.AvgUtilPct = util / float64(count)
	}
	last := len(s.points) - 1
	if last >= 0 && s.points[last].Time.Truncate(pointStep).Equal(p.Time.Truncate(pointStep)) {
		s.points[last] = p
		return
	}
	s.points = append(s.points, p)
}

// snapshot lists all nodes, sorted by name. The caller holds the lock.
func (s *Store) snapshot(now time.Time) []api.Node {
	nodes := []api.Node{}
	for name, n := range s.nodes {
		out := api.Node{Name: name, State: api.StateIdle, GPUs: []api.GPUStatus{}}
		offline := now.Sub(n.seen) > offlineAfter
		// An offline node keeps the states it had when last seen.
		at := now
		if offline {
			at = n.seen
		}
		for _, g := range n.gpus {
			st := api.GPUStatus{GPU: g.GPU, State: advisor.State(g.UtilPct, g.belowSince, at, s.idleAfter)}
			if !g.belowSince.IsZero() && !offline {
				st.IdleSinceSec = int64(now.Sub(g.belowSince).Seconds())
			}
			if st.State != api.StateIdle {
				out.State = api.StateActive
			}
			out.GPUs = append(out.GPUs, st)
		}
		if offline {
			out.State = api.StateOffline
		}
		nodes = append(nodes, out)
	}
	slices.SortFunc(nodes, func(a, b api.Node) int { return strings.Compare(a.Name, b.Name) })
	return nodes
}

// Overview is the fleet now.
func (s *Store) Overview() api.Overview {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.prune(now)

	o := api.Overview{UpdatedAt: now.UTC(), GPUHourlyUSD: s.hourlyUSD, Nodes: s.snapshot(now)}
	t := &o.Totals
	for _, n := range o.Nodes {
		if n.State == api.StateOffline {
			continue
		}
		for _, g := range n.GPUs {
			t.GPUs++
			t.PowerW += g.PowerW
			if g.State == api.StateIdle {
				t.Idle++
			} else {
				t.Busy++
			}
		}
	}
	t.IdleCostPerHourUSD = float64(t.Idle) * s.hourlyUSD
	for _, w := range s.wasted {
		t.WastedUSD += w.usd
		t.IdleKWh += w.kwh
	}
	t.ObservedSec = int64(min(now.Sub(s.start), retention).Seconds())
	return o
}

// History returns the points of the last d, oldest first.
func (s *Store) History(d time.Duration) api.History {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.prune(now)

	i := 0
	for i < len(s.points) && s.points[i].Time.Before(now.Add(-d)) {
		i++
	}
	return api.History{Points: append([]api.Point{}, s.points[i:]...)}
}

// Recommendations applies the advisor to the fleet now.
func (s *Store) Recommendations() api.Recommendations {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.prune(now)

	// The rise compares each online node with itself, so that a node joining or
	// leaving does not look like a change in load.
	var rise float64
	count := 0
	for _, n := range s.nodes {
		if now.Sub(n.seen) > offlineAfter {
			continue
		}
		last := n.recent[len(n.recent)-1]
		for _, first := range n.recent {
			if now.Sub(first.at) <= advisor.RiseWindow {
				rise += last.sum - first.sum
				count += last.n
				break
			}
		}
	}
	if count > 0 {
		rise /= float64(count)
	}
	return api.Recommendations{Items: advisor.Advise(advisor.Input{
		Nodes:        s.snapshot(now),
		UtilRise:     rise,
		GPUHourlyUSD: s.hourlyUSD,
	})}
}
