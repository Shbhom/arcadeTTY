package admission

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type acquisitionResult struct {
	id      int
	release func()
	err     error
}

func waitForQueueSize(
	t *testing.T,
	g *Gate,
	expected int,
) {
	t.Helper()

	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()

	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()

	for {
		if g.Snapshot().Waiting == expected {
			return
		}

		select {
		case <-timer.C:
			t.Fatalf(
				"expected %d waiting, got %d",
				expected,
				g.Snapshot().Waiting,
			)

		case <-ticker.C:
		}
	}
}

func newTestQueuedGate(
	t *testing.T,
	limit, maxWaiting int,
) *Gate {
	t.Helper()

	g, err := NewQueuedGate(limit, maxWaiting)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(g.CloseAdmission)

	return g
}

func TestQueuedGateFIFO(t *testing.T) {
	g := newTestQueuedGate(t, 1, 3)

	ctx := context.Background()

	release, err := g.TryAcquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	results := make(chan acquisitionResult, 3)

	for id := 1; id <= 3; id++ {
		go func(id int) {
			r, err := g.Acquire(ctx)

			results <- acquisitionResult{
				id:      id,
				release: r,
				err:     err,
			}
		}(id)

		waitForQueueSize(t, g, id)
	}

	release()

	for expected := 1; expected <= 3; expected++ {
		select {
		case result := <-results:
			if result.err != nil {
				t.Fatal(result.err)
			}

			defer result.release()

			if result.id != expected {
				t.Fatalf(
					"expected waiter %d, got %d",
					expected,
					result.id,
				)
			}

			if _, err := g.TryAcquire(ctx); !errors.Is(
				err,
				ErrCapacityReached,
			) {
				t.Fatalf("queue jumping permitted: %v", err)
			}

			result.release()

		case <-time.After(3 * time.Second):
			t.Fatal("waiter was not admitted")
		}
	}

	state := g.Snapshot()

	if state.Active != 0 || state.Waiting != 0 {
		t.Fatalf("unexpected final state: %+v", state)
	}
}

func TestQueuedGateFull(t *testing.T) {
	g := newTestQueuedGate(t, 1, 1)

	ctx := context.Background()

	release, err := g.TryAcquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		r, err := g.Acquire(waitCtx)
		if r != nil {
			r()
		}

		done <- err
	}()

	waitForQueueSize(t, g, 1)

	if _, err := g.Acquire(ctx); !errors.Is(
		err,
		ErrQueueFull,
	) {
		t.Fatalf("expected queue full error: %v", err)
	}

	cancel()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation result: %v", err)
	}

	if g.Snapshot().Waiting != 0 {
		t.Fatal("cancelled waiter remains queued")
	}
}

func TestQueuedGateCloseAdmission(t *testing.T) {
	g := newTestQueuedGate(t, 1, 2)

	ctx := context.Background()

	release, err := g.TryAcquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	results := make(chan error, 2)

	for i := 0; i < 2; i++ {
		go func() {
			r, err := g.Acquire(ctx)
			if r != nil {
				r()
			}

			results <- err
		}()
	}

	waitForQueueSize(t, g, 2)

	g.CloseAdmission()

	for i := 0; i < 2; i++ {
		if err := <-results; !errors.Is(
			err,
			ErrAdmissionClosed,
		) {
			t.Fatalf("unexpected shutdown result: %v", err)
		}
	}

	state := g.Snapshot()

	if !state.Closed ||
		state.Active != 1 ||
		state.Waiting != 0 {
		t.Fatalf("unexpected shutdown state: %+v", state)
	}

	release()

	if g.Snapshot().Active != 0 {
		t.Fatal("active reservation was not released")
	}
}

func TestQueuedGateCancellationDuringAdmission(t *testing.T) {
	g := newTestQueuedGate(t, 1, 1)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	release, err := g.TryAcquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	done := make(chan error, 1)

	go func() {
		r, err := g.Acquire(ctx)

		if r != nil {
			r()
		}

		done <- err
	}()

	waitForQueueSize(t, g, 1)

	var wg sync.WaitGroup

	wg.Add(2)

	go func() {
		defer wg.Done()
		cancel()
	}()

	go func() {
		defer wg.Done()
		release()
	}()

	wg.Wait()

	err = <-done

	// Either acquisition or cancellation may win,
	// but neither may leak capacity.
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected acquisition error: %v", err)
	}

	state := g.Snapshot()

	if state.Active != 0 || state.Waiting != 0 {
		t.Fatalf("reservation leak: %+v", state)
	}
}

func TestQueuedGateInvalidWaitingLimit(t *testing.T) {
	if _, err := NewQueuedGate(2, -1); err == nil {
		t.Fatal("accepted negative waiting limit")
	}
}
