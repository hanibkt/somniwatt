// Package server keeps the fleet now in memory and its history in SQLite, and
// serves the HTTP API.
package server

import (
	"database/sql"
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
	forgetAfter  = 24 * time.Hour   // a silent node leaves the list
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

// Store is the server's memory and database. It is safe for concurrent use.
type Store struct {
	mu          sync.Mutex
	db          *sql.DB
	now         func() time.Time
	idleAfter   time.Duration
	hourlyPrice float64
	currency    string
	nodes       map[string]*nodeState
	covered     time.Time // end of the last time counted as observed
	pruned      time.Time
}

// Open opens or creates the database at path. now is the clock; agent clocks
// are not trusted.
func Open(path string, idleAfter time.Duration, hourlyPrice float64, currency string, now func() time.Time) (*Store, error) {
	db, err := openDB(path)
	if err != nil {
		return nil, err
	}
	s := &Store{
		db:          db,
		now:         now,
		idleAfter:   idleAfter,
		hourlyPrice: hourlyPrice,
		currency:    currency,
		nodes:       map[string]*nodeState{},
	}
	if err := s.pruneDB(now()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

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
	if err := s.pruneDB(now); err != nil {
		return err
	}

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
	var usage []gpuUsage
	fleetSeconds := 0.0
	if observed {
		usage = s.usage(n, gap)
		// Nodes report in parallel: time already covered is not counted twice.
		from := n.seen
		if s.covered.After(from) {
			from = s.covered
		}
		fleetSeconds = max(0, now.Sub(from).Seconds())
		s.covered = now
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
	// Samples closer than a second replace each other, which bounds the slice.
	if l := len(n.recent); l > 1 && now.Sub(n.recent[l-2].at) < time.Second {
		n.recent = n.recent[:l-1]
	}
	n.recent = append(n.recent, utilSample{now, sum, len(gpus)})
	old := 0
	for now.Sub(n.recent[old].at) > advisor.RiseWindow {
		old++
	}
	n.recent = n.recent[old:]

	return s.save(now, r.Node, usage, fleetSeconds, s.point(now))
}

// usage is what each GPU of a node did since its last sample, taking the values
// of that sample. Idle time counts only for GPUs that were idle by then.
func (s *Store) usage(n *nodeState, gap time.Duration) []gpuUsage {
	out := make([]gpuUsage, len(n.gpus))
	for i, g := range n.gpus {
		u := gpuUsage{gpu: key(g.GPU), index: g.Index, name: g.Name,
			seconds: gap.Seconds(), utilS: g.UtilPct * gap.Seconds()}
		if advisor.State(g.UtilPct, g.belowSince, n.seen, s.idleAfter) == api.StateIdle {
			u.idleS = gap.Seconds()
			u.idleKWh = gap.Hours() * g.PowerW / 1000
		}
		out[i] = u
	}
	return out
}

// prune forgets nodes that have been silent for long.
func (s *Store) prune(now time.Time) {
	for name, n := range s.nodes {
		if now.Sub(n.seen) > forgetAfter {
			delete(s.nodes, name)
		}
	}
}

// point is the fleet now.
func (s *Store) point(now time.Time) api.Point {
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
	return p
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
func (s *Store) Overview() (api.Overview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.prune(now)

	o := api.Overview{UpdatedAt: now.UTC(), Currency: s.currency, GPUHourlyPrice: s.hourlyPrice, Nodes: s.snapshot(now)}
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
	t.IdleCostPerHour = float64(t.Idle) * s.hourlyPrice
	var observed, idle float64
	err := s.db.QueryRow(`SELECT total(observed_s), total(idle_s), total(idle_kwh) FROM fleet WHERE hour >= ?`,
		oldestHour(now)).Scan(&observed, &idle, &t.IdleKWh)
	t.WastedCost = idle / 3600 * s.hourlyPrice
	t.ObservedSec = int64(observed)
	return o, err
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
		Nodes:          s.snapshot(now),
		UtilRise:       rise,
		GPUHourlyPrice: s.hourlyPrice,
	})}
}
