package levels

import (
	"maps"
	"testing"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

func node(name, state string, idle ...int64) api.Node {
	n := api.Node{Name: name, State: state}
	for _, s := range idle {
		n.GPUs = append(n.GPUs, api.GPUStatus{IdleSinceSec: s})
	}
	return n
}

func TestAssign(t *testing.T) {
	c := Config{WarmNodes: 1, DeepAfter: 10 * time.Minute}
	withJob := node("b", api.StateIdle, 5000)
	withJob.GPUs[0].JobID = "7"
	tests := []struct {
		name   string
		nodes  []api.Node
		rising bool
		c      Config
		want   map[string]string
	}{
		{"mixed", []api.Node{node("a", api.StateActive, 0), node("b", api.StateIdle, 900), node("c", api.StateIdle, 600),
			node("d", api.StateIdle, 599), node("e", api.StateOffline, 900)}, false, c,
			map[string]string{"a": "active", "b": "deep", "c": "deep", "d": "warm"}},
		{"minimum of GPUs", []api.Node{node("a", api.StateIdle, 9000, 10), node("b", api.StateIdle, 20, 30)}, false, c,
			map[string]string{"a": "warm", "b": "light"}},
		{"tie by name", []api.Node{node("a", api.StateIdle, 700), node("b", api.StateIdle, 700)}, false, c,
			map[string]string{"a": "warm", "b": "deep"}},
		{"job is never deep", []api.Node{node("a", api.StateIdle, 1), withJob}, false, c,
			map[string]string{"a": "warm", "b": "light"}},
		{"rising", []api.Node{node("a", api.StateIdle, 9000), withJob}, true, c,
			map[string]string{"a": "warm", "b": "warm"}},
		{"keep one when none active", []api.Node{node("a", api.StateIdle, 900), node("b", api.StateIdle, 800)}, false,
			Config{DeepAfter: time.Minute}, map[string]string{"a": "deep", "b": "warm"}},
		{"none kept when one is active", []api.Node{node("a", api.StateActive, 0), node("b", api.StateIdle, 800)}, false,
			Config{DeepAfter: time.Minute}, map[string]string{"a": "active", "b": "deep"}},
	}
	for _, tt := range tests {
		if got := Assign(tt.nodes, tt.rising, tt.c); !maps.Equal(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}
