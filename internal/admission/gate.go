package admission

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var (
	ErrCapacityReached = errors.New("admission capacity reached")
	ErrAdmissionClosed = errors.New("admission is closed")
)

// Gate controls the number of concurrently admitted operations.
type Gate struct {
	mu sync.Mutex

	limit  int
	active int
	closed bool
}

// Snapshot represents the current admission state.
type Snapshot struct {
	Limit  int
	Active int
	Closed bool
}

func NewGate(limit int) (*Gate, error) {
	if limit <= 0 {
		return nil, fmt.Errorf(
			"admission limit must be positive",
		)
	}

	return &Gate{
		limit: limit,
	}, nil
}

// TryAcquire reserves a slot without waiting.
//
// The returned release function is safe to call repeatedly
// and concurrently.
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

	if g.active >= g.limit {
		return nil, ErrCapacityReached
	}

	g.active++

	var once sync.Once

	release := func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()

			g.active--
		})
	}

	return release, nil
}

// CloseAdmission prevents additional acquisitions.
// Existing slot owners retain their reservations.
func (g *Gate) CloseAdmission() {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.closed = true
}

// Snapshot returns a consistent view of admission state.
func (g *Gate) Snapshot() Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()

	return Snapshot{
		Limit:  g.limit,
		Active: g.active,
		Closed: g.closed,
	}
}
