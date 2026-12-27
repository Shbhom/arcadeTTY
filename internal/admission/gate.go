package admission

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"sync"
)

var (
	ErrCapacityReached = errors.New("admission capacity reached")
	ErrAdmissionClosed = errors.New("admission is closed")
	ErrQueueFull       = errors.New("admission queue is full")
)

type waiter struct {
	ctx     context.Context
	ready   chan struct{}
	element *list.Element
	err     error
}

type Gate struct {
	mu sync.Mutex

	limit      int
	active     int
	closed     bool
	maxWaiting int

	queue list.List
}

type Snapshot struct {
	Limit      int
	Active     int
	Closed     bool
	Waiting    int
	MaxWaiting int
}

// NewGate creates a gate without waiting capacity.
func NewGate(limit int) (*Gate, error) {
	return NewQueuedGate(limit, 0)
}

// NewQueuedGate creates a gate with bounded FIFO waiting.
func NewQueuedGate(
	limit, maxWaiting int,
) (*Gate, error) {
	if limit <= 0 {
		return nil, fmt.Errorf(
			"admission limit must be positive",
		)
	}

	if maxWaiting < 0 {
		return nil, fmt.Errorf(
			"waiting limit cannot be negative",
		)
	}

	return &Gate{
		limit:      limit,
		maxWaiting: maxWaiting,
	}, nil
}

func (g *Gate) TryAcquire(
	ctx context.Context,
) (func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.closed {
		return nil, ErrAdmissionClosed
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if g.active >= g.limit || g.queue.Len() > 0 {
		return nil, ErrCapacityReached
	}

	g.active++

	return g.newRelease(), nil
}

// Acquire reserves a slot immediately or waits in FIFO order.
//
// A cancelled context removes the waiting request.
// Successful acquisitions must be explicitly released.
func (g *Gate) Acquire(
	ctx context.Context,
) (func(), error) {
	g.mu.Lock()

	if g.closed {
		g.mu.Unlock()
		return nil, ErrAdmissionClosed
	}

	if err := ctx.Err(); err != nil {
		g.mu.Unlock()
		return nil, err
	}

	if g.active < g.limit && g.queue.Len() == 0 {
		g.active++
		g.mu.Unlock()

		return g.newRelease(), nil
	}

	if g.queue.Len() >= g.maxWaiting {
		g.mu.Unlock()
		return nil, ErrQueueFull
	}

	w := &waiter{
		ctx:   ctx,
		ready: make(chan struct{}),
	}

	w.element = g.queue.PushBack(w)

	g.mu.Unlock()

	select {
	case <-w.ready:
	case <-ctx.Done():
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	// The request is still waiting and its context
	// has been cancelled.
	if w.element != nil {
		g.queue.Remove(w.element)
		w.element = nil

		return nil, ctx.Err()
	}

	// The request was rejected during dispatch
	// or admission shutdown.
	if w.err != nil {
		return nil, w.err
	}

	// A slot was reserved, but cancellation may
	// have occurred before ownership was claimed.
	if err := ctx.Err(); err != nil {
		g.active--
		g.dispatchLocked()

		return nil, err
	}

	if g.closed {
		g.active--

		return nil, ErrAdmissionClosed
	}

	return g.newRelease(), nil
}

func (g *Gate) newRelease() func() {
	var once sync.Once

	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()

			g.active--

			g.dispatchLocked()
		})
	}
}

// dispatchLocked transfers available capacity to waiting
// requests in FIFO order.
//
// The caller must hold the gate mutex.
func (g *Gate) dispatchLocked() {
	if g.closed {
		return
	}

	for g.active < g.limit && g.queue.Len() > 0 {
		element := g.queue.Front()
		w := element.Value.(*waiter)

		g.queue.Remove(element)
		w.element = nil

		if err := w.ctx.Err(); err != nil {
			w.err = err
			close(w.ready)
			continue
		}

		// Reserve capacity before waking the waiter.
		// New arrivals cannot steal this reservation.
		g.active++

		close(w.ready)
	}
}

func (g *Gate) CloseAdmission() {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.closed {
		return
	}

	g.closed = true

	for g.queue.Len() > 0 {
		element := g.queue.Front()
		w := element.Value.(*waiter)

		g.queue.Remove(element)

		w.element = nil
		w.err = ErrAdmissionClosed

		close(w.ready)
	}
}

func (g *Gate) Snapshot() Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()

	return Snapshot{
		Limit:      g.limit,
		Active:     g.active,
		Closed:     g.closed,
		Waiting:    g.queue.Len(),
		MaxWaiting: g.maxWaiting,
	}
}
