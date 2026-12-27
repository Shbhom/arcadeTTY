package process

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

var errInjectedRecovery = errors.New(
	"temporary resource cleanup failure",
)

type recoveryTestGroup struct {
	*recordingResourceGroup

	calls     atomic.Int32
	failUntil atomic.Int32
}

func newRecoveryTestGroup(failures int32) *recoveryTestGroup {
	g := &recoveryTestGroup{
		recordingResourceGroup: &recordingResourceGroup{},
	}

	g.failUntil.Store(failures)

	return g
}

func (g *recoveryTestGroup) Close(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if g.calls.Add(1) <= g.failUntil.Load() {
		return errInjectedRecovery
	}

	return nil
}

func startRecoveryTestProcess(
	t *testing.T,
	group *recoveryTestGroup,
	delays []time.Duration,
) (*Manager, *Process) {
	t.Helper()

	m, err := newManagerWithRecovery(
		&startupFailureController{
			group: group,
		},
		delays,
	)
	if err != nil {
		t.Fatal(err)
	}

	p, err := m.Start(context.Background(), Config{
		ID:     "recovery-game",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		group.failUntil.Store(0)
		_ = p.RetryCleanup()
	})

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	return m, p
}

func TestManagerAutomaticRecovery(t *testing.T) {
	group := newRecoveryTestGroup(2)

	m, p := startRecoveryTestProcess(
		t,
		group,
		[]time.Duration{
			time.Millisecond,
			2 * time.Millisecond,
			4 * time.Millisecond,
		},
	)

	if err := p.Close(); !errors.Is(err, errInjectedRecovery) {
		t.Fatalf("unexpected initial cleanup result: %v", err)
	}

	waitForEmpty(t, m)

	if group.calls.Load() != 3 {
		t.Fatalf(
			"unexpected cleanup attempts: %d",
			group.calls.Load(),
		)
	}

	select {
	case <-p.CleanupSucceeded():
	default:
		t.Fatal("automatic recovery did not succeed")
	}
}

func TestManagerAutomaticRecoveryExhaustion(t *testing.T) {
	// Initial cleanup and all three automatic retries fail.
	group := newRecoveryTestGroup(4)

	m, p := startRecoveryTestProcess(
		t,
		group,
		[]time.Duration{
			time.Millisecond,
			2 * time.Millisecond,
			4 * time.Millisecond,
		},
	)

	if err := p.Close(); !errors.Is(err, errInjectedRecovery) {
		t.Fatalf("unexpected initial cleanup result: %v", err)
	}

	deadline := time.After(3 * time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()

	for group.calls.Load() < 4 {
		select {
		case <-deadline:
			t.Fatal("automatic retries did not complete")
		case <-ticker.C:
		}
	}

	// Ensure no additional automatic retry is scheduled.
	time.Sleep(20 * time.Millisecond)

	if group.calls.Load() != 4 {
		t.Fatal("automatic retry budget exceeded")
	}

	if m.Count() != 1 {
		t.Fatal("retry exhaustion discarded process ownership")
	}

	if _, err := m.Start(context.Background(), Config{
		ID:     "new-game",
		Binary: "/bin/sh",
	}); !errors.Is(err, ErrCleanupUnresolved) {
		t.Fatalf("unexpected admission result: %v", err)
	}

	// Manual recovery remains available after exhaustion.
	if err := m.RetryCleanup("recovery-game"); err != nil {
		t.Fatal(err)
	}

	if group.calls.Load() != 5 {
		t.Fatal("unexpected manual retry count")
	}

	if m.Count() != 0 {
		t.Fatal("manual recovery retained registration")
	}
}

func TestManagerAutomaticRecoveryShutdown(t *testing.T) {
	group := newRecoveryTestGroup(1)

	m, p := startRecoveryTestProcess(
		t,
		group,
		[]time.Duration{time.Hour},
	)

	if err := p.Close(); !errors.Is(err, errInjectedRecovery) {
		t.Fatalf("unexpected cleanup error: %v", err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	if err := m.Shutdown(ctx); !errors.Is(
		err,
		errInjectedRecovery,
	) {
		t.Fatalf("shutdown lost cleanup error: %v", err)
	}

	select {
	case <-m.shutdownStarted:
	default:
		t.Fatal("recovery cancellation was not published")
	}

	if group.calls.Load() != 1 {
		t.Fatal("unexpected automatic retry during shutdown")
	}

	if m.Count() != 1 {
		t.Fatal("shutdown lost manager ownership")
	}

	if err := m.RetryCleanup("recovery-game"); err != nil {
		t.Fatal(err)
	}

	if m.Count() != 0 {
		t.Fatal("manual recovery failed after shutdown")
	}
}
