// Package levels decides how ready each idle node should stay.
package levels

import (
	"cmp"
	"slices"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

// Config is the operator's choice.
type Config struct {
	WarmNodes int           // idle nodes kept ready
	DeepAfter time.Duration // idle time before a node could be off
}

// Assign returns the level of each online node by name. rising means load is climbing fast.
// Nodes must be sorted by name.
func Assign(nodes []api.Node, rising bool, c Config) map[string]string {
	type idleNode struct {
		name string
		sec  int64 // time idle: that of the GPU that stopped last
		job  bool
	}
	levels := make(map[string]string, len(nodes))
	var idle []idleNode
	active := false
	for _, n := range nodes {
		switch n.State {
		case api.StateOffline:
		case api.StateActive:
			levels[n.Name] = api.LevelActive
			active = true
		default:
			in := idleNode{name: n.Name}
			for i, g := range n.GPUs {
				if i == 0 || g.IdleSinceSec < in.sec {
					in.sec = g.IdleSinceSec
				}
				in.job = in.job || g.JobID != ""
			}
			idle = append(idle, in)
		}
	}

	warm := max(c.WarmNodes, 0)
	if !active {
		warm = max(warm, 1) // something must be ready for the next job
	}
	if rising {
		warm = len(idle)
	}
	slices.SortFunc(idle, func(a, b idleNode) int {
		return cmp.Or(cmp.Compare(a.sec, b.sec), cmp.Compare(a.name, b.name))
	})
	for _, n := range idle {
		switch {
		case n.job && !rising: // a node that a job holds is not ready for another
			levels[n.name] = api.LevelLight
		case warm > 0:
			levels[n.name] = api.LevelWarm
			warm--
		case !n.job && time.Duration(n.sec)*time.Second >= c.DeepAfter:
			levels[n.name] = api.LevelDeep
		default:
			levels[n.name] = api.LevelLight
		}
	}
	return levels
}
