package slurm

import (
	"context"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

type sim struct{ start time.Time }

// NewSim returns a client with made-up jobs for the nodes of "somniwatt-agent -sim".
func NewSim() Client { return sim{start: time.Now().Truncate(time.Second)} }

func (s sim) Jobs(context.Context) ([]api.Job, error) {
	job := func(id, team, node string, age time.Duration) api.Job {
		j := api.Job{ID: id, Team: team, Start: s.start.Add(-age)}
		for i := range 4 {
			j.GPUs = append(j.GPUs, api.GPURef{Node: node, Index: i})
		}
		return j
	}
	return []api.Job{
		job("4211", "vision", "sim-node-1", 3*time.Hour+12*time.Minute),
		job("4236", "language-models", "sim-node-3", 47*time.Minute),
	}, nil
}

func (sim) Sleep(_ context.Context, node string) error { return checkNode(node) }

func (sim) Wake(_ context.Context, node string) error { return checkNode(node) }
