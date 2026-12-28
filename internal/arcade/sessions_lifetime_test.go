package arcade

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/admission"
	"github.com/shubhom/arcadeTTY/internal/lifecycle"
	"github.com/shubhom/arcadeTTY/internal/process"
)

func TestSessionLifetimeConfiguration(t *testing.T) {
	t.Setenv(sessionLifetimeEnv, "")
	if err := os.Unsetenv(sessionLifetimeEnv); err != nil {
		t.Fatal(err)
	}
	if got, err := configuredSessionLifetime(); err != nil || got != time.Hour {
		t.Fatalf("default lifetime = %s, error = %v", got, err)
	}

	for _, tc := range []struct {
		name  string
		value string
		want  time.Duration
	}{
		{"custom", "90m", 90 * time.Minute},
		{"short", "250ms", 250 * time.Millisecond},
		{"empty", "", 0},
		{"zero", "0s", 0},
		{"negative", "-1s", 0},
		{"missing unit", "60", 0},
		{"invalid", "invalid", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(sessionLifetimeEnv, tc.value)
			got, err := configuredSessionLifetime()
			if got != tc.want || (err != nil) != (tc.want == 0) {
				t.Fatalf("got %s, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func awaitSessionLifetimeDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for session lifetime event")
	}
}

func TestSessionLifetimeCause(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()
	ctx, cancel := newSessionLifetimeContext(parent, time.Nanosecond)
	defer cancel()

	awaitSessionLifetimeDone(t, ctx.Done())
	if !sessionLifetimeExpired(ctx) ||
		!errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("wrong expiry: %v / %v", ctx.Err(), context.Cause(ctx))
	}
	if parent.Err() != nil {
		t.Fatal("session lifetime should not cancel the transport context directly")
	}
}

func TestSessionLifetimeParentCancellation(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	ctx, cancel := newSessionLifetimeContext(parent, time.Hour)
	defer cancel()
	cancelParent()

	awaitSessionLifetimeDone(t, ctx.Done())
	if sessionLifetimeExpired(ctx) || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("incorrect cause: %v", context.Cause(ctx))
	}
}

func TestSessionLifetimeParentDeadline(t *testing.T) {
	parent, cancelParent := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelParent()
	ctx, cancel := newSessionLifetimeContext(parent, time.Hour)
	defer cancel()

	awaitSessionLifetimeDone(t, ctx.Done())
	if sessionLifetimeExpired(ctx) || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("incorrect cause: %v", context.Cause(ctx))
	}
}

func TestSessionLifetimeGameCancellation(t *testing.T) {
	sessionCtx, cancelSession := newSessionLifetimeContext(context.Background(), time.Nanosecond)
	defer cancelSession()
	gameCtx, cancelGame := newGameExecutionContext(sessionCtx, time.Hour)
	defer cancelGame()

	awaitSessionLifetimeDone(t, gameCtx.Done())
	if !sessionLifetimeExpired(gameCtx) {
		t.Fatalf("game did not inherit session expiry: %v", context.Cause(gameCtx))
	}

	// A session timeout must make even an otherwise successful game
	// result ineligible, without misreporting the game's own deadline.
	err := validateGameResult(gameCtx, process.Result{ExitCode: 0})
	err = gameExecutionError(gameCtx, err)
	if !errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, lifecycle.ErrGameExecutionTimeout) {
		t.Fatalf("wrong game result: %v", err)
	}
}

func TestSessionLifetimeTransportFallback(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()

	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()
	ctx, cancel := newSessionLifetimeContext(parent, time.Nanosecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		watchSessionLifetime(ctx, parent, 10*time.Millisecond, server.Close)
	}()

	if err := client.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var buf [1]byte
	if _, err := client.Read(buf[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("transport was not closed by timeout fallback: %v", err)
	}
	awaitSessionLifetimeDone(t, done)
}

func TestSessionLifetimeNormalCompletion(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()
	ctx, cancel := newSessionLifetimeContext(parent, time.Hour)
	defer cancel()

	closed := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchSessionLifetime(ctx, parent, time.Millisecond, func() error {
			closed <- struct{}{}
			return nil
		})
	}()

	// The normal handler completes before its session lifetime.
	cancel()
	awaitSessionLifetimeDone(t, done)
	select {
	case <-closed:
		t.Fatal("normal completion triggered the forced transport fallback")
	default:
	}
}

func TestSessionLifetimeTransportAlreadyClosed(t *testing.T) {
	transportCtx, cancelTransport := context.WithCancel(context.Background())
	defer cancelTransport()
	ctx, cancel := newSessionLifetimeContext(transportCtx, time.Nanosecond)
	defer cancel()

	awaitSessionLifetimeDone(t, ctx.Done())
	if !sessionLifetimeExpired(ctx) {
		t.Fatal("expected session lifetime expiry before transport close")
	}
	cancelTransport()

	closed := false
	watchSessionLifetime(ctx, transportCtx, time.Hour, func() error {
		closed = true
		return nil
	})
	if closed {
		t.Fatal("forced close was called after transport context ended")
	}
}

func TestSessionLifetimeStartsAfterAdmission(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()

	gate, err := admission.NewQueuedGate(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.CloseAdmission()

	first, err := gate.Request(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Cancel()
	releaseFirst, err := first.Claim()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseFirst()

	waiting, err := gate.Request(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer waiting.Cancel()

	const timeout = 50 * time.Millisecond
	// Wait longer than a configured session lifetime while queued.
	// No session context has been created for the waiting player yet.
	<-time.After(2 * timeout)
	select {
	case <-waiting.Ready():
		t.Fatal("queued session received admission before release")
	default:
	}

	releaseFirst()
	awaitSessionLifetimeDone(t, waiting.Ready())
	releaseNext, err := waiting.Claim()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseNext()

	admittedAt := time.Now()
	ctx, cancel := newSessionLifetimeContext(parent, timeout)
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok || deadline.Before(admittedAt.Add(timeout)) {
		t.Fatalf("queued time was charged against admitted lifetime: %v", deadline)
	}
	awaitSessionLifetimeDone(t, ctx.Done())
	if !sessionLifetimeExpired(ctx) {
		t.Fatal("admitted session did not expire")
	}
	// The real session handler releases the admission slot on return.
	releaseNext()
	if gate.Snapshot().Active != 0 {
		t.Fatal("admission capacity was not recovered")
	}
}
