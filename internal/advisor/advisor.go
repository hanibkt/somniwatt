// Package advisor holds the dry-run rules: it says what it would do and changes nothing.
package advisor

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

const (
	// BusyUtilPct is the utilisation from which a GPU counts as busy.
	BusyUtilPct = 5
	// PlaceMaxUtilPct is the utilisation a GPU must be under to take a new job.
	PlaceMaxUtilPct = 80
	// RisePoints is the rise in fleet utilisation that keeps everything awake.
	RisePoints = 15
	// RiseWindow is the time over which that rise is measured.
	RiseWindow = 5 * time.Minute
)

// State classifies a GPU. belowSince is when it was first seen under BusyUtilPct.
func State(utilPct float64, belowSince, now time.Time, idleAfter time.Duration) string {
	switch {
	case utilPct >= BusyUtilPct:
		return api.StateBusy
	case now.Sub(belowSince) >= idleAfter:
		return api.StateIdle
	default:
		return api.StateCooling
	}
}

// Input is what the rules look at. Nodes must be sorted by name.
type Input struct {
	Nodes          []api.Node
	UtilRise       float64 // change in average fleet utilisation over RiseWindow, in points
	GPUHourlyPrice float64
	Currency       string
	Jobs           []api.Job // empty without Slurm; Nodes already carry JobID and Team
	Slurm          bool      // Slurm commands make sense here
}

// Longest texts of a recommendation, in characters.
const (
	maxTitle   = 70
	maxText    = 180 // Reason and Do
	maxCaution = 140
	maxItems   = 8
)

// safeName is what may appear in a command. Names come from outside.
var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Advise applies the rules and returns at most maxItems items, most valuable
// first. Offline nodes get no advice. A GPU counts in at most one saving.
//
// There is no power_cap advice: limiting an idle GPU saves almost nothing.
func Advise(in Input) []api.Recommendation {
	nodes := []api.Node{}
	for _, n := range in.Nodes {
		if n.State != api.StateOffline && len(n.GPUs) > 0 {
			nodes = append(nodes, n)
		}
	}

	items := freeJobs(in, nodes)
	if in.UtilRise >= RisePoints {
		items = append(items, keepAwake(in.UtilRise))
	} else {
		items = append(items, switchOff(in, nodes)...)
		items = append(items, placeHere(in, nodes)...)
	}
	for _, n := range nodes {
		items = append(items, unload(in, n)...)
	}

	slices.SortFunc(items, func(a, b api.Recommendation) int {
		return cmp.Or(
			cmp.Compare(rank(a), rank(b)),
			cmp.Compare(b.EstSavingPerHour, a.EstSavingPerHour),
			cmp.Compare(typeOrder[a.Type], typeOrder[b.Type]),
			cmp.Compare(a.ID, b.ID),
		)
	})
	items = items[:min(len(items), maxItems)]
	for i := range items {
		r := &items[i]
		r.Title = clip(r.Title, maxTitle)
		r.Reason = clip(r.Reason, maxText)
		r.Do = clip(r.Do, maxText)
		r.Caution = clip(r.Caution, maxCaution)
	}
	return items
}

var typeOrder = map[string]int{
	api.RecFreeJob: 1, api.RecNodeSleep: 2, api.RecOnlyNode: 3, api.RecUnload: 4, api.RecPlaceHere: 5,
}

func rank(r api.Recommendation) int {
	if r.Type == api.RecKeepAwake {
		return 0
	}
	return 1
}

func keepAwake(rise float64) api.Recommendation {
	return api.Recommendation{
		ID:     api.RecKeepAwake,
		Type:   api.RecKeepAwake,
		Title:  "Keep every machine on and wake a spare",
		Reason: fmt.Sprintf("GPU use rose by %.0f points in the last 5 minutes. More work may arrive soon.", rise),
		Do:     "Do not switch anything off now. If a machine is off, turn one back on.",
	}
}

// heldJob is what the idle GPUs of one job look like.
type heldJob struct {
	id, team    string
	total, idle int
	online      int   // GPUs of the job that report now
	sec         int64 // shortest idle time among the idle GPUs
	where       []place
}

type place struct {
	node string
	gpus []int
}

// freeJobs gives one item per job that holds idle GPUs, across all its nodes.
func freeJobs(in Input, nodes []api.Node) []api.Recommendation {
	jobs := map[string]*heldJob{}
	for _, n := range nodes {
		for _, g := range n.GPUs {
			if g.JobID == "" {
				continue
			}
			j := jobs[g.JobID]
			if j == nil {
				j = &heldJob{id: g.JobID}
				jobs[g.JobID] = j
			}
			j.total++
			j.online++
			j.team = cmp.Or(j.team, g.Team)
			if g.State != api.StateIdle {
				continue
			}
			if j.idle == 0 || g.IdleSinceSec < j.sec {
				j.sec = g.IdleSinceSec
			}
			j.idle++
			if len(j.where) == 0 || j.where[len(j.where)-1].node != n.Name {
				j.where = append(j.where, place{node: n.Name})
			}
			last := &j.where[len(j.where)-1]
			last.gpus = append(last.gpus, g.Index)
		}
	}
	// Slurm also knows about GPUs on nodes that are offline.
	for _, job := range in.Jobs {
		if j := jobs[job.ID]; j != nil {
			j.total = max(j.total, len(job.GPUs))
		}
	}

	items := []api.Recommendation{}
	for _, j := range jobs {
		if j.idle > 0 {
			items = append(items, freeJob(in, j))
		}
	}
	return items
}

func freeJob(in Input, j *heldJob) api.Recommendation {
	cost := float64(j.idle) * in.GPUHourlyPrice
	id, team := short(j.id, 16), short(j.team, 16)
	job := "Job " + id
	if team != "" {
		job += " (team " + team + ")"
	}
	them := "them"
	if j.idle == 1 {
		them = "it"
	}

	r := api.Recommendation{
		ID:    api.RecFreeJob + ":" + j.id,
		Type:  api.RecFreeJob,
		JobID: j.id,
		Team:  j.team,
		Reason: fmt.Sprintf("%s has not used %s for %s. Other jobs cannot take %s. It costs %s per hour.",
			job, where(j.where), duration(j.sec), them, money(in, cost)),
		Caution:          "A job may be loading data between two steps.",
		EstSavingPerHour: cost,
	}
	if len(j.where) == 1 {
		r.Node = j.where[0].node
		if j.idle == 1 {
			r.GPUIndex = &j.where[0].gpus[0]
		}
	}

	if j.idle == j.total {
		all := fmt.Sprintf("its %d GPUs are unused", j.total)
		if j.total == 1 {
			all = "its only GPU is unused"
		}
		r.Title = fmt.Sprintf("Check job %s: %s", id, all)
		if team != "" {
			r.Title = fmt.Sprintf("Ask team %s about job %s: %s", short(j.team, 12), short(j.id, 12), all)
		}
		r.Do = "Ask the team today whether the job is stuck or finished. Cancel it only if they agree."
	} else {
		holder := "job " + id
		if team != "" {
			holder = "team " + team
		}
		r.Title = fmt.Sprintf("Free %s held by %s", count(j.idle, "GPU"), holder)
		r.Do = fmt.Sprintf("Ask the team whether the job still needs %d GPUs. If not, resubmit it with %d.", j.total, j.total-j.idle)
		if j.online < j.total { // the others cannot be judged
			r.Do = fmt.Sprintf("Ask the team whether the job still needs all its %d GPUs.", j.total)
		}
	}
	if in.Slurm && safeName.MatchString(j.id) {
		r.Command = "scontrol show job " + j.id // only shows the job
	}
	return r
}

// idleNode reports whether no GPU of a node is working or held by a job.
func idleNode(n api.Node) bool {
	for _, g := range n.GPUs {
		if g.State != api.StateIdle || g.JobID != "" {
			return false
		}
	}
	return true
}

// shortestIdle is how long all the GPUs have been idle together.
func shortestIdle(gpus []api.GPUStatus) int64 {
	sec := gpus[0].IdleSinceSec
	for _, g := range gpus[1:] {
		sec = min(sec, g.IdleSinceSec)
	}
	return sec
}

func indexes(gpus []api.GPUStatus) []int {
	out := make([]int, len(gpus))
	for i, g := range gpus {
		out[i] = g.Index
	}
	return out
}

// switchOff advises on idle nodes: those that could be off, and the only
// one there is.
func switchOff(in Input, nodes []api.Node) []api.Recommendation {
	allIdle := true
	for _, n := range nodes {
		for _, g := range n.GPUs {
			allIdle = allIdle && g.State == api.StateIdle
		}
	}

	items := []api.Recommendation{}
	for _, n := range nodes {
		deep := n.Level == api.LevelDeep
		only := allIdle && len(nodes) == 1
		if !idleNode(n) || !deep && !only {
			continue
		}
		cost, watts := float64(len(n.GPUs))*in.GPUHourlyPrice, 0.0
		for _, g := range n.GPUs {
			watts += g.PowerW
		}
		name := short(n.Name, 24)
		verb := "have"
		if len(n.GPUs) == 1 {
			verb = "has"
		}
		r := api.Recommendation{
			Node: n.Name,
			Reason: fmt.Sprintf("%s %s not worked for %s. Keeping it on costs %s per hour.",
				allOf(len(n.GPUs), name), verb, duration(shortestIdle(n.GPUs)), money(in, cost)),
			EstSavingPerHour: cost,
			EstSavingW:       watts,
		}
		if deep {
			r.Type = api.RecNodeSleep
			r.Title = "Release or switch off " + name
			r.Do = "If nobody needs it soon, release it, rent it out or switch it off. Money is saved only then."
			r.Caution = "Turning it back on takes minutes, so a new job may have to wait."
			// Slurm knows the name without its domain; "all" would mean every node.
			host, _, _ := strings.Cut(n.Name, ".")
			if in.Slurm && safeName.MatchString(host) && !strings.EqualFold(host, "all") {
				r.Command = "sudo scontrol update NodeName=" + host + " State=POWER_DOWN_ASAP"
			}
		} else {
			r.Type = api.RecOnlyNode
			r.Title = "Switch off " + name + " if nobody needs it"
			r.Do = "If no work is coming, switch it off by hand or stop renting it. Money is saved only then."
			r.Caution = "No other machine is kept ready. Someone may have to turn it back on by hand."
		}
		r.ID = r.Type + ":" + n.Name
		items = append(items, r)
	}
	return items
}

// unload advises on a node that stays on while unused GPUs still hold data.
func unload(in Input, n api.Node) []api.Recommendation {
	if n.Level != api.LevelWarm && n.Level != api.LevelLight {
		return nil
	}
	loaded := []api.GPUStatus{}
	used := uint64(0)
	for _, g := range n.GPUs {
		if g.State == api.StateIdle && g.JobID == "" && float64(g.MemUsedMiB) > 0.1*float64(g.MemTotalMiB) {
			loaded = append(loaded, g)
			used += g.MemUsedMiB
		}
	}
	if len(loaded) == 0 {
		return nil
	}
	name := short(n.Name, 24)
	have, hold := "have", "hold"
	if len(loaded) == 1 {
		have, hold = "has", "holds"
	}
	return []api.Recommendation{{
		ID:    api.RecUnload + ":" + n.Name,
		Type:  api.RecUnload,
		Node:  n.Name,
		Title: "Close what is still loaded on " + name,
		Reason: fmt.Sprintf("%s %s not worked for %s but still %s %.1f GiB.",
			where([]place{{name, indexes(loaded)}}), have, duration(shortestIdle(loaded)), hold,
			float64(used)/1024),
		Do:      "Find the program still using the memory and close it if nobody needs it. This frees memory, not money.",
		Caution: "It may be a service that is waiting for requests.",
	}}
}

// placeHere suggests the working GPU with the most free memory for new work,
// when that lets an idle node stay unused.
func placeHere(in Input, nodes []api.Node) []api.Recommendation {
	var spare *api.Node
	var best *api.GPUStatus
	var bestNode string
	for _, n := range nodes {
		if spare == nil && idleNode(n) {
			spare = &n
		}
		for _, g := range n.GPUs {
			// Slurm gives a GPU that a job holds to no other job.
			if g.State == api.StateBusy && g.JobID == "" && g.UtilPct < PlaceMaxUtilPct && freeMiB(&g) > 0 &&
				(best == nil || freeMiB(&g) > freeMiB(best)) {
				best, bestNode = &g, n.Name
			}
		}
	}
	if spare == nil || best == nil {
		return nil
	}
	index := best.Index
	on, idle := short(bestNode, 24), short(spare.Name, 24)
	return []api.Recommendation{{
		ID:       api.RecPlaceHere,
		Type:     api.RecPlaceHere,
		Node:     bestNode,
		GPUIndex: &index,
		Title:    fmt.Sprintf("Put new work on GPU %d of %s", index, on),
		Reason: fmt.Sprintf("GPU %d of %s is at %.0f %% with %.1f GiB free. %s has not worked for %s and costs %s per hour.",
			index, on, best.UtilPct, float64(freeMiB(best))/1024, idle, duration(shortestIdle(spare.GPUs)),
			money(in, float64(len(spare.GPUs))*in.GPUHourlyPrice)),
		Do:      fmt.Sprintf("Start the next small job on %s so that %s can stay unused.", on, idle),
		Caution: "Two programs on one GPU can run out of memory.",
	}}
}

// where says "GPU 3 of node-1", or only counts when the list would be long.
func where(places []place) string {
	parts, n := []string{}, 0
	for _, p := range places {
		nums := make([]string, len(p.gpus))
		for i, g := range p.gpus {
			nums[i] = strconv.Itoa(g)
		}
		list := "GPU " + nums[0]
		if last := len(nums) - 1; last > 0 {
			list = "GPUs " + strings.Join(nums[:last], ", ") + " and " + nums[last]
		}
		parts = append(parts, list+" of "+short(p.node, 24))
		n += len(p.gpus)
	}
	if s := strings.Join(parts, " and "); len(s) <= 64 {
		return s
	}
	if len(places) == 1 {
		return count(n, "GPU") + " of " + short(places[0].node, 24)
	}
	return fmt.Sprintf("%d GPUs on %d machines", n, len(places))
}

// allOf says "All 4 GPUs of node-1".
func allOf(n int, node string) string {
	if n == 1 {
		return "The only GPU of " + node
	}
	return fmt.Sprintf("All %d GPUs of %s", n, node)
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return strconv.Itoa(n) + " " + what
}

func duration(sec int64) string {
	h, m := sec/3600, sec/60%60
	switch {
	case h >= 48:
		return fmt.Sprintf("%d days", h/24)
	case h > 0 && m > 0:
		return fmt.Sprintf("%d h %d min", h, m)
	case h > 0:
		return fmt.Sprintf("%d h", h)
	default:
		return fmt.Sprintf("%d min", m)
	}
}

func money(in Input, v float64) string {
	return strings.TrimSpace(fmt.Sprintf("%.2f %s", v, short(in.Currency, 3)))
}

// short cuts the middle out of a long name; its end often tells names apart.
func short(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 3 {
		return string(r[:n])
	}
	head := (n - 3 + 1) / 2
	return string(r[:head]) + "..." + string(r[len(r)-(n-3-head):])
}

// clip is the last guard for the length limits.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-3]) + "..."
	}
	return s
}

func freeMiB(g *api.GPUStatus) uint64 {
	if g.MemUsedMiB > g.MemTotalMiB {
		return 0
	}
	return g.MemTotalMiB - g.MemUsedMiB
}
