package gpu

import (
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

// rampPeriod is one full rise and fall of the ramping node.
const rampPeriod = 10 * time.Minute

var models = []struct {
	name        string
	memMiB      uint64
	idleW, maxW float64
}{
	{"NVIDIA A100-SXM4-40GB", 40960, 52, 400},
	{"NVIDIA L40S", 46068, 36, 350},
	{"NVIDIA H100 80GB HBM3", 81559, 70, 700},
}

type sim struct {
	nodes, gpus int
	start       time.Time
	now         func() time.Time
}

// NewSim simulates nodes of three kinds, in turn: mixed (some GPUs busy, some
// idle), fully idle, and one whose load ramps up and down.
func NewSim(nodes, gpus int) Reader {
	return &sim{nodes: nodes, gpus: gpus, start: time.Now(), now: time.Now}
}

func (s *sim) Read() ([]api.Report, error) {
	now := s.now()
	// Starts at 0, peaks after half a period.
	ramp := (1 - math.Cos(2*math.Pi*now.Sub(s.start).Seconds()/rampPeriod.Seconds())) / 2

	reports := make([]api.Report, s.nodes)
	for n := range reports {
		m := models[n%len(models)]
		r := api.Report{Node: fmt.Sprintf("sim-node-%d", n+1), Time: now.UTC()}
		for i := range s.gpus {
			var util, mem float64 // percent, fraction
			switch n % 3 {
			case 0:
				load := []struct{ util, mem float64 }{{94, 0.85}, {78, 0.6}, {52, 0.35}, {0, 0.01}}[i%4]
				util, mem = load.util, load.mem
				if util > 0 {
					util += rand.Float64()*6 - 3
				}
			case 1:
				mem = 0.01
			case 2:
				util = 95 * ramp * (1 - 0.08*float64(i%4))
				mem = 0.02 + 0.6*ramp
			}
			power := m.idleW + (m.maxW*0.92-m.idleW)*util/100 + rand.Float64()*4
			r.GPUs = append(r.GPUs, api.GPU{
				Index:       i,
				UUID:        fmt.Sprintf("GPU-sim-%d-%d", n+1, i),
				Name:        m.name,
				UtilPct:     math.Round(util),
				MemUsedMiB:  uint64(mem * float64(m.memMiB)),
				MemTotalMiB: m.memMiB,
				TempC:       math.Round(32 + 0.45*util + rand.Float64()*3),
				PowerW:      math.Round(power*10) / 10,
				PowerLimitW: m.maxW,
			})
		}
		reports[n] = r
	}
	return reports, nil
}

func (s *sim) Close() error { return nil }
