// Package slurm reads running jobs from Slurm and passes on approved power actions.
package slurm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

// Client is Slurm as the server sees it.
type Client interface {
	Jobs(ctx context.Context) ([]api.Job, error)
	Sleep(ctx context.Context, node string) error
	Wake(ctx context.Context, node string) error
}

const (
	timeout   = 10 * time.Second
	maxOutput = 64 << 20
)

var errTooLarge = errors.New("scontrol output too large")

// runner runs scontrol and returns its standard output.
type runner func(ctx context.Context, args ...string) ([]byte, error)

type client struct{ run runner }

// New returns a client that runs Slurm's own commands.
func New() Client { return client{run: scontrol} }

// capped keeps at most max bytes and fails the write that would pass it.
type capped struct {
	buf bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if len(p) > c.max-c.buf.Len() {
		return 0, errTooLarge
	}
	return c.buf.Write(p)
}

// scontrol never puts command output in its errors: it can hold private data.
func scontrol(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "scontrol", args...)
	cmd.Env = append(os.Environ(), "SLURM_TIME_FORMAT=standard")
	cmd.WaitDelay = time.Second
	out := &capped{max: maxOutput}
	cmd.Stdout = out

	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out.buf.Bytes(), nil
	case errors.Is(err, exec.ErrNotFound):
		return nil, errors.New("scontrol not found")
	case ctx.Err() != nil:
		return nil, fmt.Errorf("scontrol stopped: %w", ctx.Err())
	case errors.Is(err, errTooLarge):
		return nil, errTooLarge
	case errors.As(err, &exit):
		return nil, fmt.Errorf("scontrol failed: exit code %d", exit.ExitCode())
	}
	return nil, errors.New("could not run scontrol")
}

func (c client) Jobs(ctx context.Context) ([]api.Job, error) {
	out, err := c.run(ctx, "show", "job", "-d", "-o")
	if err != nil {
		return nil, err
	}
	return parseJobs(string(out)), nil
}

func (c client) Sleep(ctx context.Context, node string) error {
	// POWER_DOWN_ASAP drains the node: running jobs finish first.
	return c.power(ctx, node, "POWER_DOWN_ASAP")
}

func (c client) Wake(ctx context.Context, node string) error {
	return c.power(ctx, node, "POWER_UP")
}

func (c client) power(ctx context.Context, node, state string) error {
	if err := checkNode(node); err != nil {
		return err
	}
	_, err := c.run(ctx, "update", "NodeName="+node, "State="+state)
	return err
}

var nodeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)

// checkNode accepts one plain node name, never a list or "ALL".
func checkNode(node string) error {
	if !nodeName.MatchString(node) || strings.EqualFold(node, "all") {
		return errors.New("invalid node name")
	}
	return nil
}
