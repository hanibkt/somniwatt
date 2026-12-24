package replay

import (
	"container/heap"
	"slices"
	"time"
)

// reserve finds an awake idle node to take work that came back to a sleeping one.
type reserve struct {
	spans []Span
	state []uint8 // shared with simulate
	wake  time.Duration

	free    map[int]*latest // by GPU count
	sizes   []int           // GPU counts seen, ascending
	current map[string]int  // latest span of each node
	busy    map[string]bool // nodes that covered less than wake ago
	queue   []cooling       // the same, oldest first
}

type cooling struct {
	node  string
	until time.Time
}

func newReserve(spans []Span, state []uint8, wake time.Duration) *reserve {
	return &reserve{spans: spans, state: state, wake: wake,
		free: map[int]*latest{}, current: map[string]int{}, busy: map[string]bool{}}
}

// add offers the span that just started.
func (r *reserve) add(i int) {
	node := r.spans[i].Node
	r.current[node] = i
	if !r.busy[node] {
		r.push(i)
	}
}

func (r *reserve) push(i int) {
	g := r.spans[i].GPUs
	if r.free[g] == nil {
		r.free[g] = &latest{}
		at, _ := slices.BinarySearch(r.sizes, g)
		r.sizes = slices.Insert(r.sizes, at, g)
	}
	heap.Push(r.free[g], i)
}

// cover uses the smallest node that is large enough, the most recently idle first.
// That node cannot cover again for one wake time.
func (r *reserve) cover(gpus int, now time.Time) bool {
	for len(r.queue) > 0 && r.queue[0].until.Before(now) {
		node := r.queue[0].node
		r.queue = r.queue[1:]
		delete(r.busy, node)
		if i := r.current[node]; r.state[i] == awake {
			r.push(i)
		}
	}
	at, _ := slices.BinarySearch(r.sizes, gpus)
	for _, g := range r.sizes[at:] {
		for h := r.free[g]; h.Len() > 0; {
			if i := heap.Pop(h).(int); r.state[i] == awake {
				node := r.spans[i].Node
				r.busy[node] = true
				r.queue = append(r.queue, cooling{node, now.Add(r.wake)})
				return true
			}
		}
	}
	return false
}

// latest is a heap of span indexes, highest first.
type latest []int

func (h latest) Len() int           { return len(h) }
func (h latest) Less(i, j int) bool { return h[i] > h[j] }
func (h latest) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *latest) Push(x any)        { *h = append(*h, x.(int)) }
func (h *latest) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}
