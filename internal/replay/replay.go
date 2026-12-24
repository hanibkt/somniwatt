// Package replay answers "what if idle nodes had slept" from what really happened.
package replay

import (
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

// Span is a time during which no GPU of a node did any work.
type Span struct {
	Node       string
	Start, End time.Time
	GPUs       int
	AvgW       float64 // GPU power of the node over the span
	Resumed    bool    // work came back at End; false if still idle or no longer observed
}

// Policy is one way of putting nodes to sleep.
type Policy struct {
	Name       string
	SleepAfter time.Duration
	WarmNodes  int
}

// Policies are cautious, balanced and maximum, in that order.
var Policies = []Policy{
	{"cautious", 60 * time.Minute, 2},
	{"balanced", 30 * time.Minute, 1},
	{"maximum", 10 * time.Minute, 0},
}

// Run replays one policy. gPerKWh may be 0.
func Run(spans []Span, p Policy, wake time.Duration, price, gPerKWh float64) api.Scenario { panic("todo") }

// Flex is the power reached in 9 of 10 of the observed hours. observed holds the start of each
// hour with data; warm nodes and time before sleepAfter do not count.
func Flex(spans []Span, observed []time.Time, p Policy) (typicalW float64) { panic("todo") }
