// Package advisor holds the dry-run rules: it says what it would do and changes nothing.
package advisor

import (
	"fmt"
	"time"

	"github.com/hanibkt/somniwatt/internal/api"
)

const (
	// BusyUtilPct is the utilisation from which a GPU counts as busy.
	BusyUtilPct = 5
	// PlaceMaxUtilPct is the utilisation a GPU must be under to take a new job.
	PlaceMaxUtilPct = 80
	// RisePoints is the rise in fleet utilisation that keeps everything awake.
	RisePoints = 15
	// RiseWindow is the time over which that rise is measured.
	RiseWindow = 5 * time.Minute
)

// State classifies a GPU. belowSince is when it was first seen under BusyUtilPct.
func State(utilPct float64, belowSince, now time.Time, idleAfter time.Duration) string {
	switch {
	case utilPct >= BusyUtilPct:
		return api.StateBusy
	case now.Sub(belowSince) >= idleAfter:
		return api.StateIdle
	default:
		return api.StateCooling
	}
}

// Input is what the rules look at. Nodes must be sorted by name.
type Input struct {
	Nodes          []api.Node
	UtilRise       float64 // change in average fleet utilisation over RiseWindow, in points
	GPUHourlyPrice float64
	Currency       string
	Jobs           []api.Job // empty without Slurm; Nodes already carry JobID and Team
	Slurm          bool      // Slurm commands make sense here
}

// Advise applies the rules. Offline nodes get no advice.
func Advise(in Input) []api.Recommendation {
	items := []api.Recommendation{}

	rising := in.UtilRise >= RisePoints
	if rising {
		items = append(items, api.Recommendation{
			ID:     api.RecKeepAwake,
			Type:   api.RecKeepAwake,
			Title:  "Keep all nodes awake and wake a spare",
			Reason: fmt.Sprintf("Average GPU utilisation rose by %.0f points over the last 5 minutes.", in.UtilRise),
		})
	}

	// A node that is online and not fully idle already stays ready. If there is
	// none, the first idle node by name is kept awake.
	ready := false
	for _, n := range in.Nodes {
		if n.State == api.StateActive {
			ready = true
		}
	}

	var place *api.GPUStatus
	var placeNode string
	for _, n := range in.Nodes {
		if n.State == api.StateOffline || len(n.GPUs) == 0 {
			continue
		}
		busy, idle, watts := 0, 0, 0.0
		for i := range n.GPUs {
			g := &n.GPUs[i]
			watts += g.PowerW
			switch g.State {
			case api.StateBusy:
				busy++
				if g.UtilPct < PlaceMaxUtilPct && (place == nil || freeMiB(g) > freeMiB(place)) {
					place, placeNode = g, n.Name
				}
			case api.StateIdle:
				idle++
			}
		}

		if idle == len(n.GPUs) {
			if !ready {
				ready = true
				continue
			}
			if !rising {
				items = append(items, api.Recommendation{
					ID:               api.RecNodeSleep + ":" + n.Name,
					Type:             api.RecNodeSleep,
					Node:             n.Name,
					Title:            fmt.Sprintf("Put %s to sleep or release it", n.Name),
					Reason:           fmt.Sprintf("All %d GPUs are idle and another node stays ready. Estimate; money is saved only if the machine is released or switched off.", idle),
					EstSavingPerHour: float64(idle) * in.GPUHourlyPrice,
					EstSavingW:       watts,
				})
			}
			continue
		}

		if busy == 0 {
			continue
		}
		for _, g := range n.GPUs {
			if g.State != api.StateIdle {
				continue
			}
			index := g.Index
			// No saving is claimed: the machine stays on and rented, and a cap
			// barely changes what an idle GPU draws.
			items = append(items, api.Recommendation{
				ID:       fmt.Sprintf("%s:%s:%d", api.RecPowerCap, n.Name, index),
				Type:     api.RecPowerCap,
				Node:     n.Name,
				GPUIndex: &index,
				Title:    fmt.Sprintf("Limit power of GPU %d on %s", index, n.Name),
				Reason:   fmt.Sprintf("It is idle while other GPUs on the node are busy. It draws %.0f W now; limiting it saves little and no money.", g.PowerW),
			})
		}
	}

	if place != nil {
		index := place.Index
		items = append(items, api.Recommendation{
			ID:       api.RecPlaceHere,
			Type:     api.RecPlaceHere,
			Node:     placeNode,
			GPUIndex: &index,
			Title:    fmt.Sprintf("Place new jobs on GPU %d of %s", index, placeNode),
			Reason: fmt.Sprintf("It is already busy (%.0f %%) and has the most free memory (%.1f GiB). Running jobs stay where they are.",
				place.UtilPct, float64(freeMiB(place))/1024),
		})
	}
	return items
}

func freeMiB(g *api.GPUStatus) uint64 {
	if g.MemUsedMiB > g.MemTotalMiB {
		return 0
	}
	return g.MemTotalMiB - g.MemUsedMiB
}
