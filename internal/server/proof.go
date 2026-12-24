package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/hanibkt/somniwatt/internal/advisor"
	"github.com/hanibkt/somniwatt/internal/api"
	"github.com/hanibkt/somniwatt/internal/replay"
	"github.com/hanibkt/somniwatt/internal/slurm"
)

const (
	slurmEvery = 30 * time.Second
	slurmStale = 2 * time.Minute // older job data is not shown or used
	flexDays   = 14
	flexEvery  = 10 * time.Minute
	maxActions = 50
)

// shortName is how Slurm usually names a node: the host name without its domain.
func shortName(node string) string {
	short, _, _ := strings.Cut(node, ".")
	return strings.ToLower(short)
}

// job is the Slurm job that holds a GPU, or an empty one.
func (s *Store) job(node string, index int) api.Job {
	if s.now().Sub(s.jobsAt) > slurmStale {
		return api.Job{}
	}
	return s.jobs[api.GPURef{Node: shortName(node), Index: index}]
}

// jobList is each known job once.
func (s *Store) jobList() []api.Job {
	var out []api.Job
	if s.now().Sub(s.jobsAt) > slurmStale {
		return out
	}
	seen := map[string]bool{}
	for _, j := range s.jobs {
		if !seen[j.ID] {
			seen[j.ID] = true
			out = append(out, j)
		}
	}
	return out
}

func (s *Store) slurmState(now time.Time) string {
	switch {
	case s.Slurm == nil:
		return "off"
	case now.Sub(s.jobsAt) > slurmStale:
		return "error"
	default:
		return "ok"
	}
}

// ReadJobs asks Slurm for the running jobs.
func (s *Store) ReadJobs(ctx context.Context) error {
	s.mu.Lock()
	s.asked++
	number := s.asked
	s.mu.Unlock()
	jobs, err := s.Slurm.Jobs(ctx)
	if err != nil {
		return err
	}
	byGPU := map[api.GPURef]api.Job{}
	for _, j := range jobs {
		for _, g := range j.GPUs {
			byGPU[api.GPURef{Node: shortName(g.Node), Index: g.Index}] = j
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if number > s.answered {
		s.jobs, s.jobsAt, s.answered = byGPU, s.now(), number
	}
	return nil
}

// WatchJobs reads the jobs again and again until ctx ends.
func (s *Store) WatchJobs(ctx context.Context) {
	tick := time.NewTicker(slurmEvery)
	defer tick.Stop()
	failing := false
	for {
		err := s.ReadJobs(ctx)
		if err != nil && !failing {
			log.Printf("slurm: %v", err)
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// rests are the stored rests that end after since, cut at since.
func (s *Store) rests(since time.Time) ([]replay.Span, error) {
	rows, err := s.db.Query(`SELECT node, start, end, gpus, kwh, resumed FROM rests WHERE end > ? ORDER BY node, start`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []replay.Span
	for rows.Next() {
		var sp replay.Span
		var start, end int64
		var kWh float64
		if err := rows.Scan(&sp.Node, &start, &end, &sp.GPUs, &kWh, &sp.Resumed); err != nil {
			return nil, err
		}
		sp.Start, sp.End = time.Unix(start, 0), time.Unix(end, 0)
		if hours := sp.End.Sub(sp.Start).Hours(); hours > 0 {
			sp.AvgW = kWh * 1000 / hours
		}
		if sp.Start.Before(since) {
			sp.Start = since
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// Savings replays the sleep policies on the last days days.
func (s *Store) Savings(days int) (api.Savings, error) {
	s.mu.Lock()
	since := s.now().Add(-time.Duration(days) * 24 * time.Hour).Truncate(time.Hour)
	out := api.Savings{Days: days, WakeSec: int64(s.WakeTime.Seconds()), Scenarios: []api.Scenario{}}
	var observed float64
	err := s.db.QueryRow(`SELECT total(observed_s) FROM fleet WHERE hour >= ?`, since.Unix()).Scan(&observed)
	var spans []replay.Span
	if err == nil {
		spans, err = s.rests(since)
	}
	s.mu.Unlock()
	if err != nil {
		return out, err
	}

	out.ObservedSec = int64(observed)
	for _, sp := range spans {
		if sp.Resumed {
			out.Returns++
		}
	}
	rate := 0.0
	if s.Carbon != nil {
		rate = s.Carbon.GPerKWh
	}
	for _, p := range replay.Policies {
		out.Scenarios = append(out.Scenarios, replay.Run(spans, p, s.WakeTime, s.HourlyPrice, rate))
	}
	return out, nil
}

// flex is the power that sleeping nodes would have freed in 9 of 10 hours, and
// the hours behind it. It changes slowly, so it is kept for flexEvery.
func (s *Store) flex(now time.Time) (float64, int, error) {
	if !s.flexAt.IsZero() && now.Sub(s.flexAt) < flexEvery {
		return s.flexW, s.flexHours, nil
	}
	since := now.Add(-flexDays * 24 * time.Hour).Truncate(time.Hour)
	// An hour counts if at least half of it was observed.
	rows, err := s.db.Query(`SELECT hour FROM fleet WHERE hour >= ? AND observed_s >= 1800`, since.Unix())
	if err != nil {
		return 0, 0, err
	}
	var hours []time.Time
	for rows.Next() {
		var h int64
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return 0, 0, err
		}
		hours = append(hours, time.Unix(h, 0))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	spans, err := s.rests(since)
	if err != nil {
		return 0, 0, err
	}
	s.flexW = replay.Flex(spans, hours, replay.Policy{SleepAfter: s.SleepAfter, WarmNodes: s.WarmNodes})
	s.flexHours, s.flexAt = len(hours), now
	return s.flexW, s.flexHours, nil
}

// Teams is what each Slurm account held, most idle hours first.
func (s *Store) Teams(days int) (api.Teams, error) {
	out := api.Teams{Items: []api.TeamUsage{}}
	since := max(s.now().Add(-time.Duration(days)*24*time.Hour).Truncate(time.Hour).Unix(), oldestHour(s.now()))
	rows, err := s.db.Query(`SELECT team, total(gpu_s) / 3600, total(idle_s) / 3600 FROM teams
		WHERE hour >= ? GROUP BY team ORDER BY 3 DESC, 2 DESC, 1 LIMIT 200`, since)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var t api.TeamUsage
		if err := rows.Scan(&t.Team, &t.GPUHours, &t.IdleGPUHours); err != nil {
			return out, err
		}
		t.IdleCost = t.IdleGPUHours * s.HourlyPrice
		out.Items = append(out.Items, t)
	}
	return out, rows.Err()
}

// refused is an action that SomniWatt will not pass on; its text is for the operator.
type refused string

func (e refused) Error() string { return string(e) }

const (
	errActionsOff = refused("Actions are switched off on this server.")
	errUnknown    = refused("This node is not known.")
	errNotReady   = refused("Slurm cannot be read right now, so SomniWatt cannot check that the node is free.")
	errHasJob     = refused("A job holds GPUs on this node.")
	errNotDeep    = refused("This node is working, was idle too briefly, or is kept ready for the next job.")
	errRepeated   = refused("The same request was just sent. Give Slurm a few minutes.")
	errSameName   = refused("Two nodes share this short name, so Slurm could switch off the wrong one.")
	errNotFree    = refused("Slurm says this node is not free: it has work, or some is planned.")
	errKind       = refused("The kind must be sleep or wake.")
)

// Act passes one action, approved by a person, on to Slurm. Jobs are read again
// first: a node that just got a job must not be touched.
func (s *Store) Act(ctx context.Context, r api.ActionRequest) (api.Action, error) {
	a := api.Action{Node: r.Node, Kind: r.Kind, State: api.ActionSent}
	switch {
	case !s.AllowActions || s.Slurm == nil:
		return a, errActionsOff
	case r.Kind != api.ActionSleep && r.Kind != api.ActionWake:
		return a, errKind
	}
	s.acting.Lock()
	defer s.acting.Unlock()
	if r.Kind == api.ActionSleep {
		if err := s.ReadJobs(ctx); err != nil {
			return a, errNotReady
		}
	}
	if err := s.allow(r); err != nil {
		return a, err
	}

	do := s.Slurm.Wake
	if r.Kind == api.ActionSleep {
		do = s.Slurm.Sleep
	}
	err := do(ctx, shortName(r.Node))
	if errors.Is(err, slurm.ErrNotFree) {
		return a, errNotFree
	}
	if err != nil {
		a.State, a.Error = api.ActionFailed, err.Error()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a.Time = s.now().UTC()
	if a.State == api.ActionSent && r.Kind == api.ActionSleep {
		s.asleep[r.Node] = true
	}
	_, err = s.db.Exec(`INSERT INTO actions VALUES (?, ?, ?, ?, ?)`, a.Time.Unix(), a.Node, a.Kind, a.State, a.Error)
	return a, err
}

// allow checks an action against the fleet now.
func (s *Store) allow(r api.ActionRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for _, n := range s.snapshot(now, s.rise(now) >= advisor.RisePoints) {
		if n.Name != r.Node {
			continue
		}
		var last int64
		if err := s.db.QueryRow(`SELECT coalesce(max(t), 0) FROM actions WHERE node = ? AND kind = ? AND state = ?`,
			r.Node, r.Kind, api.ActionSent).Scan(&last); err != nil {
			return fmt.Errorf("database: %w", err)
		}
		if now.Sub(time.Unix(last, 0)) < s.WakeTime {
			return errRepeated
		}
		for name := range s.nodes {
			if name != n.Name && shortName(name) == shortName(n.Name) {
				return errSameName
			}
		}
		if r.Kind == api.ActionWake {
			return nil
		}
		for ref := range s.jobs {
			if ref.Node == shortName(n.Name) {
				return errHasJob
			}
		}
		if n.Level != api.LevelDeep {
			return errNotDeep
		}
		return nil
	}
	return errUnknown
}

// Actions is the log, newest first.
func (s *Store) Actions() (api.Actions, error) {
	out := api.Actions{Items: []api.Action{}}
	rows, err := s.db.Query(`SELECT t, node, kind, state, error FROM actions ORDER BY rowid DESC LIMIT ?`, maxActions)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var a api.Action
		var t int64
		if err := rows.Scan(&t, &a.Node, &a.Kind, &a.State, &a.Error); err != nil {
			return out, err
		}
		a.Time = time.Unix(t, 0).UTC()
		out.Items = append(out.Items, a)
	}
	return out, rows.Err()
}

// loadAsleep finds the nodes whose last action was to sleep, so that they can
// still be woken after a restart.
func (s *Store) loadAsleep() error {
	rows, err := s.db.Query(`SELECT node, kind FROM actions WHERE state = ? ORDER BY rowid`, api.ActionSent)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var node, kind string
		if err := rows.Scan(&node, &kind); err != nil {
			return err
		}
		if kind == api.ActionSleep {
			s.asleep[node] = true
		} else {
			delete(s.asleep, node)
		}
	}
	return rows.Err()
}

func isRefused(err error) bool {
	var r refused
	return errors.As(err, &r)
}
