package process

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestManagerAdmissionBlockedByCleanupFailure(t *testing.T) {
	expectedErr := errors.New("resource cleanup failed")

	firstGroup := &recordingResourceGroup{
		closeErr: expectedErr,
	}

	secondGroup := &recordingResourceGroup{}

	m, err := NewManagerWithController(
		managerResourceGroups{
			"game-1": firstGroup,
			"game-2": secondGroup,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := m.Start(ctx, Config{
		ID:     "game-1",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		firstGroup.closeErr = nil
		_ = p.RetryCleanup()
	})

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	if err := p.Close(); !errors.Is(err, expectedErr) {
		t.Fatalf("unexpected cleanup error: %v", err)
	}

	cfg := Config{
		ID:     "game-2",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	}

	// New game admission must remain blocked.
	if _, err := m.Start(ctx, cfg); !errors.Is(
		err,
		ErrCleanupUnresolved,
	) {
		t.Fatalf("unexpected admission result: %v", err)
	}

	if secondGroup.attachedCommand != nil {
		t.Fatal("blocked game reached resource attachment")
	}

	if m.Count() != 1 {
		t.Fatal("unexpected manager registration count")
	}

	// A failed retry must not reopen admission.
	if err := m.RetryCleanup("game-1"); !errors.Is(
		err,
		expectedErr,
	) {
		t.Fatalf("unexpected retry error: %v", err)
	}

	if _, err := m.Start(ctx, cfg); !errors.Is(
		err,
		ErrCleanupUnresolved,
	) {
		t.Fatal("failed retry reopened game admission")
	}

	// Recover the failed resources.
	firstGroup.closeErr = nil

	if err := m.RetryCleanup("game-1"); err != nil {
		t.Fatal(err)
	}

	// Admission must automatically reopen.
	next, err := m.Start(ctx, cfg)
	if err != nil {
		t.Fatalf("admission remained blocked: %v", err)
	}

	t.Cleanup(func() {
		_ = next.Close()
	})

	if _, err := next.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	if err := next.Close(); err != nil {
		t.Fatal(err)
	}

	waitForEmpty(t, m)
}

func TestManagerAdmissionDuringCleanupRetry(t *testing.T) {
	m := NewManager()

	// Simulate a process undergoing a retry after
	// its initial cleanup attempt failed.
	p := &Process{
		done:             make(chan struct{}),
		cleanupDone:      make(chan struct{}),
		cleanupSucceeded: make(chan struct{}),
		info: Info{
			ID:           "retrying-game",
			State:        StateExited,
			CleanupState: CleanupRunning,
		},
	}

	close(p.done)
	close(p.cleanupDone)

	m.mu.Lock()
	m.processes["retrying-game"] = p
	m.mu.Unlock()

	_, err := m.Start(context.Background(), Config{
		ID:     "new-game",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})

	if !errors.Is(err, ErrCleanupUnresolved) {
		t.Fatalf("unexpected admission result: %v", err)
	}

	// Simulate successful retry completion.
	p.setCleanupState(CleanupSucceeded)
	close(p.cleanupSucceeded)

	m.deregister("retrying-game", p)

	if m.Count() != 0 {
		t.Fatal("recovered process remained registered")
	}
}
