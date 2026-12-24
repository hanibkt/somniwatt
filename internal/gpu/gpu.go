// Package gpu reads GPUs, either real ones through NVML or simulated ones.
package gpu

import "github.com/hanibkt/somniwatt/internal/api"

// Reader returns one report per node it can see.
type Reader interface {
	Read() ([]api.Report, error)
	Close() error
}
