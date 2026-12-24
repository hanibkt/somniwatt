package advisor

import (
	"reflect"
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

func gpu(index int, state string, util float64, freeMiB uint64) api.GPUStatus {
	return api.GPUStatus{
		GPU:   api.GPU{Index: index, UtilPct: util, MemTotalMiB: 40000, MemUsedMiB: 40000 - freeMiB, PowerW: 50},
		State: state,
	}
}

func node(name, state string, gpus ...api.GPUStatus) api.Node {
	return api.Node{Name: name, State: state, GPUs: gpus}
}

func TestAdvise(t *testing.T) {
	busy := func(i int, util float64, free uint64) api.GPUStatus { return gpu(i, api.StateBusy, util, free) }
	idle := func(i int) api.GPUStatus { return gpu(i, api.StateIdle, 0, 40000) }
	cool := func(i int) api.GPUStatus { return gpu(i, api.StateCooling, 0, 40000) }
	act, idl, off := api.StateActive, api.StateIdle, api.StateOffline

	tests := []struct {
		name  string
		nodes []api.Node
		rise  float64
		want  []string
	}{
		{"empty", nil, 0, []string{}},
		{"power cap beside busy", []api.Node{node("a", act, busy(0, 90, 100), idle(1))}, 0,
			[]string{"power_cap:a:1"}},
		{"no power cap beside cooling only", []api.Node{node("a", act, cool(0), idle(1))}, 0, []string{}},
		{"sleep idle node", []api.Node{node("a", act, busy(0, 90, 100)), node("b", idl, idle(0), idle(1))}, 0,
			[]string{"node_sleep:b"}},
		{"cooling node stays ready", []api.Node{node("a", idl, idle(0)), node("b", act, cool(0))}, 0,
			[]string{"node_sleep:a"}},
		{"never the only node", []api.Node{node("a", idl, idle(0))}, 0, []string{}},
		{"keep one of the idle nodes", []api.Node{node("a", idl, idle(0)), node("b", idl, idle(0)), node("c", idl, idle(0))}, 0,
			[]string{"node_sleep:b", "node_sleep:c"}},
		{"offline is not awake and gets nothing", []api.Node{node("a", off, busy(0, 50, 100), idle(1)), node("b", idl, idle(0))}, 0,
			[]string{}},
		{"place on most free busy GPU under 80", []api.Node{
			node("a", act, busy(0, 60, 1000), busy(1, 80, 30000)),
			node("b", act, busy(0, 79, 2000), cool(1))}, 0,
			[]string{"place_here"}},
		{"rise below threshold", []api.Node{node("a", act, busy(0, 90, 1)), node("b", idl, idle(0))}, 14.9,
			[]string{"node_sleep:b"}},
		{"keep awake blocks sleep", []api.Node{node("a", act, busy(0, 90, 1), idle(1)), node("b", idl, idle(0))}, 15,
			[]string{"keep_awake", "power_cap:a:1"}},
	}
	for _, tc := range tests {
		items := Advise(Input{Nodes: tc.nodes, UtilRise: tc.rise, GPUHourlyPrice: 2.5})
		got := []string{}
		for _, r := range items {
			got = append(got, r.ID)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAdviseDetails(t *testing.T) {
	items := Advise(Input{GPUHourlyPrice: 2.5, Nodes: []api.Node{
		node("a", api.StateActive, gpu(0, api.StateBusy, 40, 1000), gpu(1, api.StateBusy, 70, 9000)),
		node("b", api.StateIdle, gpu(0, api.StateIdle, 0, 1), gpu(1, api.StateIdle, 0, 1)),
	}})
	if len(items) != 2 {
		t.Fatalf("got %+v", items)
	}
	if s := items[0]; s.EstSavingPerHour != 5 || s.EstSavingW != 100 {
		t.Errorf("sleep saving: %+v", s)
	}
	if p := items[1]; p.Node != "a" || p.GPUIndex == nil || *p.GPUIndex != 1 {
		t.Errorf("place: %+v", p)
	}
}
