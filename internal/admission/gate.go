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
	ErrTicketNotReady  = errors.New("admission ticket is not ready")
	ErrTicketClaimed   = errors.New("admission ticket already claimed")
)

type ticketState uint8

const (
	ticketQueued ticketState = iota
	ticketReserved
	ticketClaimed
	ticketFailed
)

// Ticket represents a queued or reserved admission request.
//
// A reservation does not become execution-owned until Claim
// succeeds. Until then, cancellation automatically releases it.
type Ticket struct {
	gate *Gate
	ctx  context.Context

	ready   chan struct{}
	element *list.Element

	state ticketState
	err   error

	stopCancellation func() bool
}

type Gate struct {
	mu sync.Mutex

	limit      int
	active     int
	closed     bool
	maxWaiting int

	queue    list.List
	reserved map[*Ticket]struct{}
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
		reserved:   make(map[*Ticket]struct{}),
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

// Request registers a non-blocking admission request.
//
// Available capacity is reserved immediately. Otherwise,
// the ticket is placed in the bounded FIFO queue.
func (g *Gate) Request(
	ctx context.Context,
) (*Ticket, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.closed {
		return nil, ErrAdmissionClosed
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	immediate := g.active < g.limit &&
		g.queue.Len() == 0

	if !immediate && g.queue.Len() >= g.maxWaiting {
		return nil, ErrQueueFull
	}

	t := &Ticket{
		gate:  g,
		ctx:   ctx,
		ready: make(chan struct{}),
		state: ticketQueued,
	}

	if immediate {
		g.reserveLocked(t)
	} else {
		t.element = g.queue.PushBack(t)
	}

	t.stopCancellation = context.AfterFunc(ctx, func() {
		t.cancel(ctx.Err())
	})

	return t, nil
}

// Acquire preserves the blocking admission API.
func (g *Gate) Acquire(
	ctx context.Context,
) (func(), error) {
	ticket, err := g.Request(ctx)
	if err != nil {
		return nil, err
	}

	<-ticket.Ready()

	return ticket.Claim()
}

// Ready closes when a ticket is reserved or fails.
//
// Callers must still Claim the reservation before execution.
func (t *Ticket) Ready() <-chan struct{} {
	return t.ready
}

// Position returns the ticket's current one-based queue
// position. The boolean is false when it is no longer queued.
func (t *Ticket) Position() (int, bool) {
	g := t.gate

	g.mu.Lock()
	defer g.mu.Unlock()

	if t.state != ticketQueued {
		return 0, false
	}

	position := 1

	for element := g.queue.Front(); element != nil; element = element.Next() {
		if element.Value.(*Ticket) == t {
			return position, true
		}

		position++
	}

	return 0, false
}

// Err reports a failed or cancelled reservation.
func (t *Ticket) Err() error {
	g := t.gate

	g.mu.Lock()
	defer g.mu.Unlock()

	if t.state == ticketFailed {
		return t.err
	}

	if t.state != ticketClaimed {
		return t.ctx.Err()
	}

	return nil
}

// Claim transfers reservation ownership to the caller.
//
// After a successful claim, context cancellation no longer
// releases capacity. The returned release function must be
// called when execution and resource cleanup have completed.
func (t *Ticket) Claim() (func(), error) {
	g := t.gate

	g.mu.Lock()
	defer g.mu.Unlock()

	switch t.state {
	case ticketFailed:
		return nil, t.err

	case ticketClaimed:
		return nil, ErrTicketClaimed
	}

	if err := t.ctx.Err(); err != nil {
		g.cancelLocked(t, err)
		g.dispatchLocked()

		return nil, err
	}

	if g.closed {
		g.cancelLocked(t, ErrAdmissionClosed)

		return nil, ErrAdmissionClosed
	}

	if t.state != ticketReserved {
		return nil, ErrTicketNotReady
	}

	delete(g.reserved, t)

	t.state = ticketClaimed
	t.stopCancellationLocked()

	return g.newRelease(), nil
}

// Cancel abandons a queued or unclaimed reservation.
//
// A claimed ticket cannot be released through cancellation.
func (t *Ticket) Cancel() {
	t.cancel(context.Canceled)
}

func (t *Ticket) cancel(err error) {
	g := t.gate

	g.mu.Lock()
	defer g.mu.Unlock()

	g.cancelLocked(t, err)
	g.dispatchLocked()
}

func (t *Ticket) stopCancellationLocked() {
	if t.stopCancellation != nil {
		t.stopCancellation()
		t.stopCancellation = nil
	}
}

// reserveLocked reserves capacity before publishing readiness.
// The caller must hold the gate mutex.
func (g *Gate) reserveLocked(t *Ticket) {
	if t.element != nil {
		g.queue.Remove(t.element)
		t.element = nil
	}

	t.state = ticketReserved

	g.active++
	g.reserved[t] = struct{}{}

	close(t.ready)
}

// cancelLocked abandons a request that has not been claimed.
// The caller must hold the gate mutex.
func (g *Gate) cancelLocked(t *Ticket, err error) {
	switch t.state {
	case ticketQueued:
		g.queue.Remove(t.element)
		t.element = nil

		t.state = ticketFailed
		t.err = err

		t.stopCancellationLocked()

		close(t.ready)

	case ticketReserved:
		delete(g.reserved, t)

		g.active--

		t.state = ticketFailed
		t.err = err

		t.stopCancellationLocked()

	case ticketClaimed, ticketFailed:
		// Ownership has already transferred or ended.
	}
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

// dispatchLocked reserves available capacity for waiting
// tickets in FIFO order.
//
// The caller must hold the gate mutex.
func (g *Gate) dispatchLocked() {
	if g.closed {
		return
	}

	for g.active < g.limit && g.queue.Len() > 0 {
		element := g.queue.Front()
		ticket := element.Value.(*Ticket)

		if err := ticket.ctx.Err(); err != nil {
			g.cancelLocked(ticket, err)
			continue
		}

		g.reserveLocked(ticket)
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
		ticket := g.queue.Front().Value.(*Ticket)

		g.cancelLocked(ticket, ErrAdmissionClosed)
	}

	for ticket := range g.reserved {
		g.cancelLocked(ticket, ErrAdmissionClosed)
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
