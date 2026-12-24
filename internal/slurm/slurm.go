// Package slurm reads running jobs from Slurm and passes on approved power actions.
package slurm

import (
	"context"

	"github.com/hanibkt/somniwatt/internal/api"
)

// Client is Slurm as the server sees it.
type Client interface {
	Jobs(ctx context.Context) ([]api.Job, error)
	Sleep(ctx context.Context, node string) error
	Wake(ctx context.Context, node string) error
}

// New returns a client that runs Slurm's own commands.
func New() Client { panic("todo") }

// NewSim returns a client with made-up jobs for the nodes of "somniwatt-agent -sim".
func NewSim() Client { panic("todo") }
