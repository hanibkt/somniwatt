// Package api is the wire contract between the agent, the server and the dashboard.
package api

import "time"

// GPU is one reading of one GPU.
type GPU struct {
	Index       int     `json:"index"`
	UUID        string  `json:"uuid"`
	Name        string  `json:"name"`
	UtilPct     float64 `json:"utilPct"`
	MemUsedMiB  uint64  `json:"memUsedMiB"`
	MemTotalMiB uint64  `json:"memTotalMiB"`
	TempC       float64 `json:"tempC"`
	PowerW      float64 `json:"powerW"`
	PowerLimitW float64 `json:"powerLimitW"`
}

// Report is what an agent sends.
type Report struct {
	Node string    `json:"node"`
	Time time.Time `json:"time"`
	GPUs []GPU     `json:"gpus"`
}

// GPU and node states.
const (
	StateBusy    = "busy"
	StateCooling = "cooling"
	StateIdle    = "idle"
	StateActive  = "active" // node with at least one GPU that is not idle
	StateOffline = "offline"
)

// GPUStatus is a GPU as the server sees it.
type GPUStatus struct {
	GPU
	State        string `json:"state"` // busy, cooling or idle
	IdleSinceSec int64  `json:"idleSinceSec"`
}

// Node is one machine.
type Node struct {
	Name  string      `json:"name"`
	State string      `json:"state"` // active, idle or offline
	GPUs  []GPUStatus `json:"gpus"`
}

// Totals covers online nodes.
type Totals struct {
	GPUs            int     `json:"gpus"`
	Busy            int     `json:"busy"` // busy or cooling
	Idle            int     `json:"idle"`
	PowerW          float64 `json:"powerW"`
	IdleCostPerHour float64 `json:"idleCostPerHour"`
	WastedCost      float64 `json:"wastedCost"`
	IdleKWh         float64 `json:"idleKWh"`
	ObservedSec     int64   `json:"observedSec"`
}

// Overview answers GET /v1/overview. Nodes are sorted by name.
type Overview struct {
	UpdatedAt      time.Time `json:"updatedAt"`
	Currency       string    `json:"currency"` // ISO 4217 code of every amount
	GPUHourlyPrice float64   `json:"gpuHourlyPrice"`
	Totals         Totals    `json:"totals"`
	Nodes          []Node    `json:"nodes"`
}

// Point is the fleet at one moment.
type Point struct {
	Time       time.Time `json:"time"`
	AvgUtilPct float64   `json:"avgUtilPct"`
	PowerW     float64   `json:"powerW"`
	IdleGPUs   int       `json:"idleGPUs"`
}

// History answers GET /v1/history, oldest first.
type History struct {
	Points []Point `json:"points"`
}

// Recommendation types.
const (
	RecPowerCap  = "power_cap"
	RecNodeSleep = "node_sleep"
	RecPlaceHere = "place_here"
	RecKeepAwake = "keep_awake"
)

// Recommendation is advice only; nothing is executed.
type Recommendation struct {
	ID               string  `json:"id"`
	Type             string  `json:"type"`
	Node             string  `json:"node,omitempty"`
	GPUIndex         *int    `json:"gpuIndex,omitempty"`
	Title            string  `json:"title"`
	Reason           string  `json:"reason"`
	EstSavingPerHour float64 `json:"estSavingPerHour"`
	EstSavingW       float64 `json:"estSavingW"`
}

// Recommendations answers GET /v1/recommendations.
type Recommendations struct {
	Items []Recommendation `json:"items"`
}
