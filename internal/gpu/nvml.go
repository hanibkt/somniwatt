//go:build linux && cgo

package gpu

import (
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/NVIDIA/go-nvml/pkg/nvml"

	"github.com/hanibkt/somniwatt/internal/api"
)

type nvmlReader struct{ node string }

// NewNVML opens NVML for this machine. It only reads.
func NewNVML(node string) (Reader, error) {
	if ret := nvml.Init(); ret != nvml.SUCCESS {
		return nil, fmt.Errorf("nvml init: %s", nvml.ErrorString(ret))
	}
	return &nvmlReader{node}, nil
}

func (r *nvmlReader) Read() ([]api.Report, error) {
	count, ret := nvml.DeviceGetCount()
	if ret != nvml.SUCCESS {
		return nil, fmt.Errorf("nvml device count: %s", nvml.ErrorString(ret))
	}
	report := api.Report{Node: r.node, Time: time.Now().UTC()}
	for i := range count {
		g, ret := read(i)
		if ret != nvml.SUCCESS {
			// Leave the GPU out: a zero reading would look idle.
			log.Printf("gpu %d skipped: %s", i, nvml.ErrorString(ret))
			continue
		}
		report.GPUs = append(report.GPUs, g)
	}
	if len(report.GPUs) == 0 {
		return nil, errors.New("no readable GPU")
	}
	return []api.Report{report}, nil
}

// read fails if utilisation or memory is missing; the other values may be 0.
func read(i int) (api.GPU, nvml.Return) {
	g := api.GPU{Index: i}
	d, ret := nvml.DeviceGetHandleByIndex(i)
	if ret != nvml.SUCCESS {
		return g, ret
	}
	util, ret := d.GetUtilizationRates()
	if ret != nvml.SUCCESS {
		return g, ret
	}
	mem, ret := d.GetMemoryInfo()
	if ret != nvml.SUCCESS {
		return g, ret
	}
	g.UtilPct = float64(util.Gpu)
	g.MemUsedMiB, g.MemTotalMiB = mem.Used>>20, mem.Total>>20
	if v, ret := d.GetUUID(); ret == nvml.SUCCESS {
		g.UUID = v
	}
	if v, ret := d.GetName(); ret == nvml.SUCCESS {
		g.Name = v
	}
	if v, ret := d.GetTemperature(nvml.TEMPERATURE_GPU); ret == nvml.SUCCESS {
		g.TempC = float64(v)
	}
	if v, ret := d.GetPowerUsage(); ret == nvml.SUCCESS {
		g.PowerW = float64(v) / 1000
	}
	if v, ret := d.GetPowerManagementLimit(); ret == nvml.SUCCESS {
		g.PowerLimitW = float64(v) / 1000
	}
	return g, nvml.SUCCESS
}

func (r *nvmlReader) Close() error {
	if ret := nvml.Shutdown(); ret != nvml.SUCCESS {
		return fmt.Errorf("nvml shutdown: %s", nvml.ErrorString(ret))
	}
	return nil
}
