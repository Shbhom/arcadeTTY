package admission

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func newTicketTestGate(t *testing.T) *Gate {
	t.Helper()

	g, err := NewQueuedGate(1, 4)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(g.CloseAdmission)

	return g
}

func requestTestTicket(
	t *testing.T,
	g *Gate,
	ctx context.Context,
) *Ticket {
	t.Helper()

	ticket, err := g.Request(ctx)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(ticket.Cancel)

	return ticket
}

func claimTestTicket(
	t *testing.T,
	ticket *Ticket,
) func() {
	t.Helper()

	select {
	case <-ticket.Ready():
	case <-time.After(3 * time.Second):
		t.Fatal("ticket did not become ready")
	}

	release, err := ticket.Claim()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(release)

	return release
}

func assertTicketCapacity(
	t *testing.T,
	g *Gate,
	active, waiting int,
) {
	t.Helper()

	snapshot := g.Snapshot()

	if snapshot.Active != active ||
		snapshot.Waiting != waiting {
		t.Fatalf(
			"unexpected admission state: %+v; want active=%d waiting=%d",
			snapshot,
			active,
			waiting,
		)
	}
}

func TestTicketImmediateReservation(t *testing.T) {
	g := newTicketTestGate(t)

	ticket := requestTestTicket(
		t, g, context.Background(),
	)

	select {
	case <-ticket.Ready():
	default:
		t.Fatal("immediate reservation was not published")
	}

	assertTicketCapacity(t, g, 1, 0)

	if _, err := g.TryAcquire(context.Background()); !errors.Is(
		err, ErrCapacityReached,
	) {
		t.Fatalf("reservation did not protect capacity: %v", err)
	}

	release := claimTestTicket(t, ticket)

	if _, err := ticket.Claim(); !errors.Is(
		err, ErrTicketClaimed,
	) {
		t.Fatalf("duplicate claim: %v", err)
	}

	release()

	assertTicketCapacity(t, g, 0, 0)
}

func TestTicketQueuePosition(t *testing.T) {
	g := newTicketTestGate(t)
	ctx := context.Background()

	first := requestTestTicket(t, g, ctx)
	second := requestTestTicket(t, g, ctx)
	third := requestTestTicket(t, g, ctx)

	if position, queued := second.Position(); !queued || position != 1 {
		t.Fatalf("second ticket position: %d", position)
	}

	if position, queued := third.Position(); !queued || position != 2 {
		t.Fatalf("third ticket position: %d", position)
	}

	if _, err := second.Claim(); !errors.Is(
		err, ErrTicketNotReady,
	) {
		t.Fatalf("premature claim: %v", err)
	}

	second.Cancel()

	if position, queued := third.Position(); !queued || position != 1 {
		t.Fatalf("updated queue position: %d", position)
	}

	first.Cancel()

	release := claimTestTicket(t, third)

	assertTicketCapacity(t, g, 1, 0)

	release()

	assertTicketCapacity(t, g, 0, 0)
}

func TestTicketCancelQueued(t *testing.T) {
	g := newTicketTestGate(t)

	first := requestTestTicket(
		t, g, context.Background(),
	)

	waiting := requestTestTicket(
		t, g, context.Background(),
	)

	waiting.Cancel()

	select {
	case <-waiting.Ready():
	default:
		t.Fatal("cancelled ticket did not become ready")
	}

	if _, err := waiting.Claim(); !errors.Is(
		err, context.Canceled,
	) {
		t.Fatalf("unexpected cancellation result: %v", err)
	}

	assertTicketCapacity(t, g, 1, 0)

	first.Cancel()

	assertTicketCapacity(t, g, 0, 0)
}

func TestTicketCancelUnclaimedReservation(t *testing.T) {
	g := newTicketTestGate(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	first := requestTestTicket(t, g, ctx)

	second := requestTestTicket(
		t, g, context.Background(),
	)

	// Simulate a disconnected player after reservation
	// but before the game execution command claims it.
	cancel()

	release := claimTestTicket(t, second)

	if _, err := first.Claim(); !errors.Is(
		err, context.Canceled,
	) {
		t.Fatalf("cancelled reservation was claimable: %v", err)
	}

	assertTicketCapacity(t, g, 1, 0)

	release()

	assertTicketCapacity(t, g, 0, 0)
}

func TestTicketClaimedOwnershipSurvivesCancellation(t *testing.T) {
	g := newTicketTestGate(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ticket := requestTestTicket(t, g, ctx)

	release := claimTestTicket(t, ticket)

	cancel()
	ticket.Cancel()

	// Process cleanup still owns this capacity.
	assertTicketCapacity(t, g, 1, 0)

	if _, err := g.TryAcquire(context.Background()); !errors.Is(
		err, ErrCapacityReached,
	) {
		t.Fatalf("claimed capacity was released early: %v", err)
	}

	release()
	release()

	assertTicketCapacity(t, g, 0, 0)
}

func TestTicketCloseAdmission(t *testing.T) {
	g := newTicketTestGate(t)
	ctx := context.Background()

	first := requestTestTicket(t, g, ctx)
	second := requestTestTicket(t, g, ctx)

	g.CloseAdmission()

	for _, ticket := range []*Ticket{first, second} {
		select {
		case <-ticket.Ready():
		default:
			t.Fatal("shutdown did not publish ticket failure")
		}

		if _, err := ticket.Claim(); !errors.Is(
			err, ErrAdmissionClosed,
		) {
			t.Fatalf("unexpected shutdown result: %v", err)
		}
	}

	assertTicketCapacity(t, g, 0, 0)
}

func TestTicketShutdownPreservesClaimedOwnership(t *testing.T) {
	g := newTicketTestGate(t)
	ctx := context.Background()

	first := requestTestTicket(t, g, ctx)
	release := claimTestTicket(t, first)

	second := requestTestTicket(t, g, ctx)

	g.CloseAdmission()

	if _, err := second.Claim(); !errors.Is(
		err, ErrAdmissionClosed,
	) {
		t.Fatalf("waiting ticket survived shutdown: %v", err)
	}

	assertTicketCapacity(t, g, 1, 0)

	release()

	assertTicketCapacity(t, g, 0, 0)
}

func TestTicketConcurrentClaimAndCancellation(t *testing.T) {
	g := newTicketTestGate(t)

	for i := 0; i < 100; i++ {
		ctx, cancel := context.WithCancel(context.Background())

		ticket, err := g.Request(ctx)
		if err != nil {
			cancel()
			t.Fatal(err)
		}

		var wg sync.WaitGroup

		var release func()
		var claimErr error

		wg.Add(2)

		go func() {
			defer wg.Done()

			release, claimErr = ticket.Claim()
		}()

		go func() {
			defer wg.Done()

			cancel()
			ticket.Cancel()
		}()

		wg.Wait()

		if claimErr == nil {
			assertTicketCapacity(t, g, 1, 0)

			release()
		} else if !errors.Is(claimErr, context.Canceled) {
			t.Fatalf("unexpected claim result: %v", claimErr)
		}

		assertTicketCapacity(t, g, 0, 0)
	}
}
