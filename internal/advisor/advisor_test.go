package advisor

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

func TestState(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		util  float64
		below time.Duration
		want  string
	}{
		{"at threshold", 5, time.Hour, api.StateBusy},
		{"just below", 4.9, 0, api.StateCooling},
		{"not long enough", 0, 10*time.Minute - time.Second, api.StateCooling},
		{"long enough", 0, 10 * time.Minute, api.StateIdle},
	}
	for _, tc := range tests {
		if got := State(tc.util, now.Add(-tc.below), now, 10*time.Minute); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func gpu(index int, state string, util float64, usedMiB uint64) api.GPUStatus {
	g := api.GPUStatus{
		GPU:   api.GPU{Index: index, UtilPct: util, MemTotalMiB: 40960, MemUsedMiB: usedMiB, PowerW: 50},
		State: state,
	}
	if state == api.StateIdle {
		g.IdleSinceSec = 7800
	}
	return g
}

func busy(i int) api.GPUStatus { return gpu(i, api.StateBusy, 40, 10240) }
func idle(i int) api.GPUStatus { return gpu(i, api.StateIdle, 0, 0) }
func cool(i int) api.GPUStatus { return gpu(i, api.StateCooling, 0, 0) }
func full(i int) api.GPUStatus { return gpu(i, api.StateIdle, 0, 20480) }

func held(g api.GPUStatus, job, team string) api.GPUStatus {
	g.JobID, g.Team = job, team
	return g
}

func node(name, level string, gpus ...api.GPUStatus) api.Node {
	state := api.StateIdle
	for _, g := range gpus {
		if g.State != api.StateIdle {
			state = api.StateActive
		}
	}
	if level == "" {
		state = api.StateOffline
	}
	return api.Node{Name: name, State: state, Level: level, GPUs: gpus}
}

func ids(items []api.Recommendation) []string {
	out := []string{}
	for _, r := range items {
		out = append(out, r.ID)
	}
	return out
}

func TestAdvise(t *testing.T) {
	const act, warm, light, deep, off = api.LevelActive, api.LevelWarm, api.LevelLight, api.LevelDeep, ""
	nodes := func(n ...api.Node) []api.Node { return n }

	tests := []struct {
		name  string
		nodes []api.Node
		rise  float64
		want  []string
	}{
		{"empty", nil, 0, []string{}},
		{"node without GPUs", nodes(node("a", warm)), 0, []string{}},
		{"deep node sleeps", nodes(node("a", act, gpu(0, api.StateBusy, 90, 0)), node("b", deep, idle(0))), 0,
			[]string{"node_sleep:b"}},
		{"warm node beside work stays", nodes(node("a", act, cool(0)), node("b", warm, idle(0))), 0, []string{}},
		{"single PC", nodes(node("pc", warm, idle(0))), 0, []string{"only_node:pc"}},
		{"single PC at deep", nodes(node("pc", deep, idle(0))), 0, []string{"node_sleep:pc"}},
		{"last ready node", nodes(node("a", warm, idle(0)), node("b", deep, idle(0), idle(1))), 0,
			[]string{"node_sleep:b", "only_node:a"}},
		{"two ready nodes", nodes(node("a", warm, idle(0)), node("b", light, idle(0))), 0, []string{}},
		{"rise below threshold", nodes(node("a", warm, idle(0))), 14.9, []string{"only_node:a"}},
		{"rise blocks sleep", nodes(node("a", warm, idle(0)), node("b", deep, idle(0))), 15, []string{"keep_awake"}},
		{"no power cap", nodes(node("a", act, gpu(0, api.StateBusy, 90, 0), idle(1))), 0, []string{}},
		{"one item per job", nodes(
			node("a", act, held(busy(0), "7", "v"), held(idle(1), "7", "v"), held(idle(2), "7", "v")),
			node("b", act, held(idle(0), "7", "v"))), 0, []string{"free_job:7"}},
		{"job node is not slept", nodes(node("a", deep, held(idle(0), "7", ""), idle(1))), 0, []string{"free_job:7"}},
		{"busy job", nodes(node("a", act, held(busy(0), "7", ""), held(cool(1), "7", ""))), 0, []string{}},
		{"unload warm and light", nodes(node("a", warm, full(0), cool(1)), node("b", light, full(0), cool(1))), 0,
			[]string{"unload:a", "unload:b"}},
		{"no unload at 10 percent, deep or active", nodes(
			node("a", warm, gpu(0, api.StateIdle, 0, 4096), cool(1)),
			node("b", deep, full(0)), node("c", act, full(0), cool(1))), 0, []string{"node_sleep:b"}},
		{"place once", nodes(node("a", act, busy(0), busy(1)), node("b", warm, idle(0))), 0, []string{"place_here"}},
		{"no place without idle node", nodes(node("a", act, busy(0), idle(1))), 0, []string{}},
		{"no place on a job's GPU", nodes(node("a", act, held(busy(0), "7", "")), node("b", warm, idle(0))), 0, []string{}},
		{"offline ignored", nodes(node("a", off, held(full(0), "7", "")), node("b", warm, idle(0))), 0,
			[]string{"only_node:b"}},
		{"keep awake first, then money", nodes(
			node("a", act, held(idle(0), "7", ""), held(busy(1), "7", "")),
			node("b", act, held(idle(0), "8", ""), held(idle(1), "8", "")),
			node("c", warm, full(0))), 20,
			[]string{"keep_awake", "free_job:8", "free_job:7", "unload:c"}},
	}
	for _, tc := range tests {
		got := ids(Advise(Input{Nodes: tc.nodes, UtilRise: tc.rise, GPUHourlyPrice: 2.5}))
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFreeJobWording(t *testing.T) {
	in := Input{Currency: "EUR", GPUHourlyPrice: 2.5, Slurm: true, Nodes: []api.Node{
		node("node-1", api.LevelActive, held(busy(0), "4821", "vision"), held(idle(3), "4821", "vision")),
	}}
	r := Advise(in)[0]
	if r.Title != "Free 1 GPU held by team vision" ||
		r.Reason != "Job 4821 (team vision) has not used GPU 3 of node-1 for 2 h 10 min. Other jobs cannot take it. It costs 2.50 EUR per hour." ||
		r.Do != "Ask the team whether the job still needs 2 GPUs. If not, resubmit it with 1." ||
		r.Command != "scontrol show job 4821" || r.EstSavingPerHour != 2.5 || r.EstSavingW != 0 {
		t.Errorf("part idle: %+v", r)
	}

	// A GPU on an offline node is still part of the job.
	in.Nodes[0].GPUs = in.Nodes[0].GPUs[1:]
	if r := Advise(in)[0]; !strings.Contains(r.Title, "all 1") && !strings.Contains(r.Title, "only GPU") {
		t.Errorf("all idle: %+v", r)
	}
	in.Jobs = []api.Job{{ID: "4821", GPUs: make([]api.GPURef, 2)}}
	if r := Advise(in)[0]; !strings.HasPrefix(r.Title, "Free 1 GPU") {
		t.Errorf("job with a GPU elsewhere: %+v", r)
	}
}

func TestUnsafeNamesStayOutOfCommands(t *testing.T) {
	for _, name := range []string{"a; rm -rf /", "-x", "a b", "$(x)"} {
		for _, r := range Advise(Input{Slurm: true, Nodes: []api.Node{
			node(name, api.LevelDeep, idle(0)),
			node("z", api.LevelActive, held(idle(0), name, name)),
		}}) {
			if r.Command != "" {
				t.Errorf("%q: %s", name, r.Command)
			}
		}
	}
}

func TestLimitsOrderAndSavings(t *testing.T) {
	long := strings.Repeat("n", 250)
	gpus := func(f func(int) api.GPUStatus, job string) []api.GPUStatus {
		out := []api.GPUStatus{}
		for i := range 16 {
			g := f(i)
			if job != "" {
				g = held(g, job, long+"tea")
			}
			out = append(out, g)
		}
		return out
	}
	in := Input{Currency: "EUR", GPUHourlyPrice: 9999, Slurm: true}
	for i := range 12 {
		in.Nodes = append(in.Nodes, node(fmt.Sprintf("%s%03d", long, i), api.LevelDeep, gpus(idle, "")...))
	}
	in.Nodes = append(in.Nodes,
		node(long+"w01", api.LevelWarm, gpus(full, "")...),
		node(long+"x01", api.LevelActive, gpus(idle, long+"job")...),
		node(long+"x02", api.LevelActive, gpus(idle, long+"job")...),
		node(long+"x03", api.LevelActive, gpus(idle, long+"two")...))

	// Each case on its own, so that no type is cut off by the item limit.
	cases := []Input{in}
	for _, n := range in.Nodes[11:] {
		one := in
		one.Nodes = []api.Node{n}
		cases = append(cases, one)
	}
	pair := in
	pair.Nodes = []api.Node{node(long+"a", api.LevelActive, busy(0)), node(long+"b", api.LevelWarm, full(0))}
	cases = append(cases, pair)

	for _, c := range cases {
		items := Advise(c)
		if len(items) == 0 || len(items) > maxItems {
			t.Fatalf("%d items", len(items))
		}
		for _, r := range items {
			for _, x := range []struct {
				text string
				max  int
			}{{r.Title, 70}, {r.Reason, 180}, {r.Do, 180}, {r.Caution, 140}} {
				if len(x.text) > x.max || strings.HasSuffix(x.text, "...") {
					t.Errorf("%d characters, limit %d: %s", len(x.text), x.max, x.text)
				}
			}
		}
		if again := Advise(c); !slices.Equal(ids(items), ids(again)) {
			t.Error("order changes")
		}
		total, saved := 0.0, 0.0
		for _, n := range c.Nodes {
			total += float64(len(n.GPUs)) * c.GPUHourlyPrice
		}
		for _, r := range items {
			saved += r.EstSavingPerHour
		}
		if saved > total {
			t.Errorf("saved %v of %v", saved, total)
		}
	}
}
