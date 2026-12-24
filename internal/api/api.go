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
	JobID        string `json:"jobID,omitempty"` // Slurm job holding the GPU
	Team         string `json:"team,omitempty"`  // Slurm account of that job
}

// Node is one machine.
type Node struct {
	Name  string      `json:"name"`
	State string      `json:"state"` // active, idle or offline
	Level string      `json:"level"` // where it should be: active, warm, light or deep; empty when offline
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
	Carbon         *Carbon   `json:"carbon,omitempty"` // only if the country or a rate is set
	Flex           Flex      `json:"flex"`
	Slurm          string    `json:"slurm"`          // off, ok or error
	ActionsAllowed bool      `json:"actionsAllowed"` // an operator may approve actions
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
	RecFreeJob   = "free_job"  // a job holds GPUs it does not use
	RecOnlyNode  = "only_node" // the only node, or the last one ready, is idle
	RecUnload    = "unload"    // idle GPUs still have a model loaded
)

// Recommendation is advice only; nothing is executed. Texts are short, plain
// English for a person who does not know SomniWatt's rules.
type Recommendation struct {
	ID               string  `json:"id"`
	Type             string  `json:"type"`
	Node             string  `json:"node,omitempty"`
	GPUIndex         *int    `json:"gpuIndex,omitempty"`
	JobID            string  `json:"jobID,omitempty"`
	Team             string  `json:"team,omitempty"`
	Title            string  `json:"title"`             // what to do, at most 70 characters
	Reason           string  `json:"reason"`            // the facts behind it, at most 180
	Do               string  `json:"do"`                // the concrete next step, at most 180
	Caution          string  `json:"caution,omitempty"` // what could go wrong, at most 140
	Command          string  `json:"command,omitempty"` // to copy; never run by SomniWatt
	EstSavingPerHour float64 `json:"estSavingPerHour"`
	EstSavingW       float64 `json:"estSavingW"`
}

// Recommendations answers GET /v1/recommendations.
type Recommendations struct {
	Items []Recommendation `json:"items"`
}

// Job is a running Slurm job that holds GPUs. This is all SomniWatt keeps of a
// job: user names, job names, commands, scripts and paths are never kept.
type Job struct {
	ID    string
	Team  string // Slurm account
	Start time.Time
	GPUs  []GPURef
}

// GPURef names one GPU.
type GPURef struct {
	Node  string
	Index int
}

// Node levels, from ready to off.
const (
	LevelActive = "active" // working
	LevelWarm   = "warm"   // idle, kept ready for the next job
	LevelLight  = "light"  // on, with nothing loaded in GPU memory: ready in seconds
	LevelDeep   = "deep"   // could be off: ready in minutes
)

// Carbon is an estimate from the average electricity mix of a place.
type Carbon struct {
	GPerKWh float64 `json:"gPerKWh"`
	Country string  `json:"country,omitempty"` // ISO 3166 code, if the rate comes from the table
	Source  string  `json:"source"`            // where the rate comes from, with its year
	IdleKg  float64 `json:"idleKg"`            // CO2 of the idle energy of the last 30 days
}

// Flex is the GPU power that could be cut without touching any work: nodes at
// level deep. It is what a site could offer to a grid operator.
type Flex struct {
	NowW     float64 `json:"nowW"`
	TypicalW float64 `json:"typicalW"` // reached in 9 of 10 observed hours
	Hours    int     `json:"hours"`    // observed hours behind TypicalW
}

// Scenario is one sleep policy replayed on what really happened.
type Scenario struct {
	Name           string  `json:"name"` // cautious, balanced or maximum
	SleepAfterMin  int     `json:"sleepAfterMin"`
	WarmNodes      int     `json:"warmNodes"`
	FreedGPUHours  float64 `json:"freedGPUHours"`
	Value          float64 `json:"value"` // freed hours x price: only if they are sold or used
	KWh            float64 `json:"kWh"`   // GPU energy avoided
	CO2Kg          float64 `json:"co2Kg"`
	Sleeps         int     `json:"sleeps"`
	Covered        int     `json:"covered"` // work came back to a sleeping node, a warm one could take it
	Delayed        int     `json:"delayed"` // work came back and had to wait for a wake-up
	LongestWaitSec int64   `json:"longestWaitSec"`
}

// Savings answers GET /v1/savings?days=14: "what if", on past data.
type Savings struct {
	Days        int        `json:"days"`
	ObservedSec int64      `json:"observedSec"`
	WakeSec     int64      `json:"wakeSec"`   // assumed time to wake a node
	Returns     int        `json:"returns"`   // times work came back to an idle node
	Scenarios   []Scenario `json:"scenarios"` // cautious, balanced, maximum
}

// TeamUsage is one Slurm account over the last 30 days.
type TeamUsage struct {
	Team         string  `json:"team"`
	GPUHours     float64 `json:"gpuHours"`
	IdleGPUHours float64 `json:"idleGPUHours"`
	IdleCost     float64 `json:"idleCost"`
}

// Teams answers GET /v1/teams, most idle hours first.
type Teams struct {
	Items []TeamUsage `json:"items"`
}

// Action kinds and states.
const (
	ActionSleep = "sleep"
	ActionWake  = "wake"

	ActionSent   = "sent" // Slurm accepted it; the node may take minutes
	ActionFailed = "failed"
)

// ActionRequest is the body of POST /v1/actions, sent when a person approves.
type ActionRequest struct {
	Node string `json:"node"`
	Kind string `json:"kind"`
}

// Action is one approved action, kept as a log.
type Action struct {
	Time  time.Time `json:"time"`
	Node  string    `json:"node"`
	Kind  string    `json:"kind"`
	State string    `json:"state"`
	Error string    `json:"error,omitempty"`
}

// Actions answers GET /v1/actions, newest first, at most 50.
type Actions struct {
	Items []Action `json:"items"`
}
