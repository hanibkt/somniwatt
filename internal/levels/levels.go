// Package levels decides how ready each idle node should stay.
package levels

import (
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
func Assign(nodes []api.Node, rising bool, c Config) map[string]string { panic("todo") }
