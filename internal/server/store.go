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
	"github.com/hanibkt/somniwatt/internal/levels"
	"github.com/hanibkt/somniwatt/internal/slurm"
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
	seen    time.Time
	gpus    []gpuState
	recent  []utilSample // the last advisor.RiseWindow
	free    time.Time    // a rest cannot start earlier: a job held a GPU, or the GPUs changed
	restKWh float64      // energy since the rest started
}

// restSince is when the node last had work or a job, zero if a GPU works now.
func (n *nodeState) restSince() time.Time {
	t := n.free
	for _, g := range n.gpus {
		if g.belowSince.IsZero() {
			return time.Time{}
		}
		if g.belowSince.After(t) {
			t = g.belowSince
		}
	}
	return t
}

// Options are the operator's settings.
type Options struct {
	IdleAfter    time.Duration
	HourlyPrice  float64
	Currency     string
	WarmNodes    int           // idle nodes kept ready
	SleepAfter   time.Duration // idle time before a node could be off
	WakeTime     time.Duration // assumed time to wake a node
	Carbon       *api.Carbon   // rate only; nil without one
	Slurm        slurm.Client  // nil without Slurm
	AllowActions bool
}

// Store is the server's memory and database. It is safe for concurrent use.
type Store struct {
	Options
	mu      sync.Mutex
	db      *sql.DB
	now     func() time.Time
	nodes   map[string]*nodeState
	covered time.Time // end of the last time counted as observed
	pruned  time.Time

	acting sync.Mutex // one action at a time

	jobs            map[api.GPURef]api.Job // by short node name
	jobsAt          time.Time              // last successful reading
	asked, answered int                    // numbers the questions to Slurm, so that an old answer never wins
	asleep          map[string]bool        // nodes put to sleep and not seen since

	flexW     float64 // cached, see flex
	flexHours int
	flexAt    time.Time
}

// Open opens or creates the database at path. now is the clock; agent clocks
// are not trusted.
func Open(path string, o Options, now func() time.Time) (*Store, error) {
	db, err := openDB(path)
	if err != nil {
		return nil, err
	}
	s := &Store{
		Options: o,
		db:      db,
		now:     now,
		nodes:   map[string]*nodeState{},
		asleep:  map[string]bool{},
	}
	err = s.pruneDB(now())
	if err == nil {
		err = s.loadAsleep()
	}
	if err != nil {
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
	observed := !n.seen.IsZero() && gap >= 0 && gap <= offlineAfter
	before := map[string]time.Time{}
	var usage []gpuUsage
	var rest *restSpan
	fleetSeconds := 0.0
	if observed {
		usage = s.usage(r.Node, n, gap)
		if since := n.restSince(); !since.IsZero() {
			for _, g := range n.gpus {
				n.restKWh += gap.Hours() * g.PowerW / 1000
			}
			rest = &restSpan{start: since, gpus: len(n.gpus), kWh: n.restKWh}
		}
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
	held := s.held(r.Node, gpus)
	if held || s.slurmState(now) == "error" || !sameGPUs(n.gpus, gpus) {
		n.free = now
	}
	n.gpus, n.seen = gpus, now
	delete(s.asleep, r.Node)

	if since := n.restSince(); rest == nil || !since.Equal(rest.start) {
		n.restKWh = 0
		if rest != nil {
			rest.resumed = held || since.IsZero()
		}
	}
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

	return s.save(now, r.Node, usage, rest, fleetSeconds, s.point(now))
}

// held reports whether a job holds a GPU of the node.
func (s *Store) held(node string, gpus []gpuState) bool {
	return slices.ContainsFunc(gpus, func(g gpuState) bool { return s.job(node, g.Index).ID != "" })
}

func sameGPUs(a, b []gpuState) bool {
	return slices.EqualFunc(a, b, func(x, y gpuState) bool { return key(x.GPU) == key(y.GPU) })
}

// usage is what each GPU of a node did since its last sample, taking the values
// of that sample. Idle time counts only for GPUs that were idle by then.
func (s *Store) usage(node string, n *nodeState, gap time.Duration) []gpuUsage {
	out := make([]gpuUsage, len(n.gpus))
	for i, g := range n.gpus {
		u := gpuUsage{gpu: key(g.GPU), index: g.Index, name: g.Name,
			seconds: gap.Seconds(), utilS: g.UtilPct * gap.Seconds(), team: s.job(node, g.Index).Team}
		if advisor.State(g.UtilPct, g.belowSince, n.seen, s.IdleAfter) == api.StateIdle {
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
			if advisor.State(g.UtilPct, g.belowSince, now, s.IdleAfter) == api.StateIdle {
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
func (s *Store) snapshot(now time.Time, rising bool) []api.Node {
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
			st := api.GPUStatus{GPU: g.GPU, State: advisor.State(g.UtilPct, g.belowSince, at, s.IdleAfter)}
			if !g.belowSince.IsZero() && !offline {
				st.IdleSinceSec = int64(now.Sub(g.belowSince).Seconds())
			}
			if !offline {
				job := s.job(name, g.Index)
				st.JobID, st.Team = job.ID, job.Team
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
	for name := range s.asleep {
		if s.nodes[name] == nil {
			nodes = append(nodes, api.Node{Name: name, State: api.StateOffline, GPUs: []api.GPUStatus{}})
		}
	}
	slices.SortFunc(nodes, func(a, b api.Node) int { return strings.Compare(a.Name, b.Name) })
	level := levels.Assign(nodes, rising, levels.Config{WarmNodes: s.WarmNodes, DeepAfter: s.SleepAfter})
	for i := range nodes {
		nodes[i].Level = level[nodes[i].Name]
	}
	return nodes
}

// Overview is the fleet now.
func (s *Store) Overview() (api.Overview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.prune(now)

	o := api.Overview{UpdatedAt: now.UTC(), Currency: s.Currency, GPUHourlyPrice: s.HourlyPrice,
		Nodes: s.snapshot(now, s.rise(now) >= advisor.RisePoints), Slurm: s.slurmState(now), ActionsAllowed: s.AllowActions}
	t := &o.Totals
	for _, n := range o.Nodes {
		if n.State == api.StateOffline {
			continue
		}
		for _, g := range n.GPUs {
			t.GPUs++
			t.PowerW += g.PowerW
			if n.Level == api.LevelDeep {
				o.Flex.NowW += g.PowerW
			}
			if g.State == api.StateIdle {
				t.Idle++
			} else {
				t.Busy++
			}
		}
	}
	t.IdleCostPerHour = float64(t.Idle) * s.HourlyPrice
	var observed, idle float64
	err := s.db.QueryRow(`SELECT total(observed_s), total(idle_s), total(idle_kwh) FROM fleet WHERE hour >= ?`,
		oldestHour(now)).Scan(&observed, &idle, &t.IdleKWh)
	t.WastedCost = idle / 3600 * s.HourlyPrice
	t.ObservedSec = int64(observed)
	if err != nil {
		return o, err
	}
	if s.Carbon != nil {
		c := *s.Carbon
		c.IdleKg = t.IdleKWh * c.GPerKWh / 1000
		o.Carbon = &c
	}
	o.Flex.TypicalW, o.Flex.Hours, err = s.flex(now)
	return o, err
}

// Recommendations applies the advisor to the fleet now.
func (s *Store) Recommendations() api.Recommendations {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.prune(now)
	rise := s.rise(now)
	return api.Recommendations{Items: advisor.Advise(advisor.Input{
		Nodes:          s.snapshot(now, rise >= advisor.RisePoints),
		UtilRise:       rise,
		GPUHourlyPrice: s.HourlyPrice,
		Currency:       s.Currency,
		Jobs:           s.jobList(),
		Slurm:          s.Slurm != nil,
	})}
}

// rise is the change in average utilisation over advisor.RiseWindow, in points.
func (s *Store) rise(now time.Time) float64 {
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
	return rise
}
