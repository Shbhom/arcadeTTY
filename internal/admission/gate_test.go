package admission

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func TestGateInvalidLimit(t *testing.T) {
	for _, limit := range []int{0, -1, -100} {
		if _, err := NewGate(limit); err == nil {
			t.Errorf("accepted invalid limit: %d", limit)
		}
	}
}

func TestGateCapacity(t *testing.T) {
	g, err := NewGate(2)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()

	first, err := g.TryAcquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first()

	second, err := g.TryAcquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer second()

	if _, err := g.TryAcquire(ctx); !errors.Is(
		err,
		ErrCapacityReached,
	) {
		t.Fatalf("expected capacity rejection: %v", err)
	}

	if got := g.Snapshot().Active; got != 2 {
		t.Fatalf("expected 2 active slots, got %d", got)
	}

	first()

	third, err := g.TryAcquire(ctx)
	if err != nil {
		t.Fatal(err)
	}

	third()
	second()

	if got := g.Snapshot().Active; got != 0 {
		t.Fatalf("expected no active slots, got %d", got)
	}
}

func TestGateConcurrentAcquisition(t *testing.T) {
	const (
		limit    = 6
		attempts = 100
	)

	g, err := NewGate(limit)
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		release func()
		err     error
	}

	results := make(chan result, attempts)
	start := make(chan struct{})

	for i := 0; i < attempts; i++ {
		go func() {
			<-start

			release, err := g.TryAcquire(
				context.Background(),
			)

			results <- result{
				release: release,
				err:     err,
			}
		}()
	}

	close(start)

	var acquired int
	var rejected int
	var releases []func()

	for i := 0; i < attempts; i++ {
		r := <-results

		switch {
		case r.err == nil:
			acquired++
			releases = append(releases, r.release)

		case errors.Is(r.err, ErrCapacityReached):
			rejected++

		default:
			t.Errorf("unexpected error: %v", r.err)
		}
	}

	for _, release := range releases {
		defer release()
	}

	if acquired != limit {
		t.Fatalf(
			"expected %d acquisitions, got %d",
			limit,
			acquired,
		)
	}

	if rejected != attempts-limit {
		t.Fatalf("unexpected rejection count: %d", rejected)
	}

	if got := g.Snapshot().Active; got != limit {
		t.Fatalf("unexpected active count: %d", got)
	}

	for _, release := range releases {
		release()
	}

	if g.Snapshot().Active != 0 {
		t.Fatal("active slot leak")
	}
}

func TestGateConcurrentRelease(t *testing.T) {
	g, err := NewGate(2)
	if err != nil {
		t.Fatal(err)
	}

	first, err := g.TryAcquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	second, err := g.TryAcquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer second()

	var wg sync.WaitGroup

	for i := 0; i < 100; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()
			first()
		}()
	}

	wg.Wait()

	if got := g.Snapshot().Active; got != 1 {
		t.Fatalf("expected one remaining slot, got %d", got)
	}

	second()

	if g.Snapshot().Active != 0 {
		t.Fatal("slot was not released")
	}
}

func TestGateCloseAdmission(t *testing.T) {
	g, err := NewGate(2)
	if err != nil {
		t.Fatal(err)
	}

	release, err := g.TryAcquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	g.CloseAdmission()
	g.CloseAdmission()

	if _, err := g.TryAcquire(
		context.Background(),
	); !errors.Is(err, ErrAdmissionClosed) {
		t.Fatalf("expected closed admission error: %v", err)
	}

	state := g.Snapshot()

	if !state.Closed || state.Active != 1 {
		t.Fatalf("unexpected state: %+v", state)
	}

	release()

	state = g.Snapshot()

	if !state.Closed || state.Active != 0 {
		t.Fatalf("unexpected final state: %+v", state)
	}
}

func TestGateCancelledContext(t *testing.T) {
	g, err := NewGate(2)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := g.TryAcquire(ctx); !errors.Is(
		err,
		context.Canceled,
	) {
		t.Fatalf("expected cancellation: %v", err)
	}

	if g.Snapshot().Active != 0 {
		t.Fatal("cancelled acquisition consumed a slot")
	}
}
