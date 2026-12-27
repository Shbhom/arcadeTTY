package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

func newTestManager(t *testing.T) *Manager {
	t.Helper()

	m := NewManager()

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(
			context.Background(),
			5*time.Second,
		)
		defer cancel()

		if err := m.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})

	return m
}

func testConfig(id string) Config {
	return Config{
		ID:          id,
		Binary:      "/bin/sleep",
		Args:        []string{"60"},
		GracePeriod: 200 * time.Millisecond,
	}
}

func TestManagerStart(t *testing.T) {
	m := newTestManager(t)

	p, err := m.Start(
		context.Background(),
		testConfig("game-1"),
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("process cleanup failed: %v", err)
		}
	})

	if m.Count() != 1 {
		t.Fatalf("expected 1 process, got %d", m.Count())
	}

	found, exists := m.Get("game-1")

	if !exists {
		t.Fatal("process not registered")
	}

	if found != p {
		t.Fatal("unexpected process returned")
	}

	if len(m.List()) != 1 {
		t.Fatal("expected one process snapshot")
	}
}

func TestManagerDuplicateID(t *testing.T) {
	m := newTestManager(t)

	p, err := m.Start(
		context.Background(),
		testConfig("game-1"),
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("process cleanup failed: %v", err)
		}
	})

	_, err = m.Start(
		context.Background(),
		testConfig("game-1"),
	)

	if !errors.Is(err, ErrProcessExists) {
		t.Fatalf("expected ErrProcessExists, got %v", err)
	}

	if m.Count() != 1 {
		t.Fatal("duplicate process was registered")
	}
}

func waitForEmpty(t *testing.T, m *Manager) {
	t.Helper()

	deadline := time.After(3 * time.Second)

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		if m.Count() == 0 {
			return
		}

		select {
		case <-deadline:
			t.Fatalf(
				"registry not empty: %d processes",
				m.Count(),
			)

		case <-ticker.C:
		}
	}
}

func TestManagerCleanupAfterExit(t *testing.T) {
	m := newTestManager(t)

	p, err := m.Start(context.Background(), Config{
		ID:     "short-game",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("process did not exit")
	}

	// An exited process must remain registered
	// until its cleanup attempt has completed.
	if m.Count() != 1 {
		t.Fatalf("expected 1 registered process, got %d", m.Count())
	}

	found, exists := m.Get("short-game")
	if !exists || found != p {
		t.Fatal("exited process missing from registry")
	}

	infos := m.List()
	if len(infos) != 1 {
		t.Fatalf("expected 1 process snapshot, got %d", len(infos))
	}

	if infos[0].State != StateExited {
		t.Fatalf("unexpected process state: %v", infos[0].State)
	}

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	waitForEmpty(t, m)

	if _, exists := m.Get("short-game"); exists {
		t.Fatal("cleaned process still registered")
	}
}

func TestManagerConcurrentStart(t *testing.T) {
	m := newTestManager(t)

	const players = 15

	var wg sync.WaitGroup

	for i := 0; i < players; i++ {
		wg.Add(1)

		go func(i int) {
			defer wg.Done()

			id := fmt.Sprintf("game-%d", i)

			p, err := m.Start(
				context.Background(),
				testConfig(id),
			)

			if err != nil {
				t.Errorf("start %s: %v", id, err)
				return
			}

			t.Cleanup(func() {
				if err := p.Close(); err != nil {
					t.Errorf("process cleanup failed: %v", err)
				}
			})
		}(i)
	}

	wg.Wait()

	if m.Count() != players {
		t.Fatalf(
			"expected %d processes, got %d",
			players,
			m.Count(),
		)
	}
}

func TestManagerShutdown(t *testing.T) {
	m := newTestManager(t)

	processes := make([]*Process, 0, 5)

	for i := 0; i < 5; i++ {
		p, err := m.Start(
			context.Background(),
			testConfig(fmt.Sprintf("game-%d", i)),
		)

		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			if err := p.Close(); err != nil {
				t.Errorf("process cleanup failed: %v", err)
			}
		})
		processes = append(processes, p)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	if err := m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	for _, p := range processes {
		select {
		case <-p.Done():
		default:
			t.Fatal("process survived manager shutdown")
		}
	}

	if count := m.Count(); count != 0 {
		t.Fatalf(
			"shutdown returned with %d registered processes",
			count,
		)
	}

	if len(m.List()) != 0 {
		t.Fatal("registry not empty after shutdown")
	}

	_, err := m.Start(
		context.Background(),
		testConfig("new-game"),
	)

	if !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("expected ErrManagerClosed, got %v", err)
	}
}

func TestManagerShutdownAlreadyClosedPTY(t *testing.T) {
	m := NewManager()

	processes := make([]*Process, 0, 3)

	for _, id := range []string{
		"game-1",
		"game-2",
		"game-3",
	} {
		p, err := m.Start(context.Background(), Config{
			ID:          id,
			Binary:      "/bin/sh",
			Args:        []string{"-c", "exec sleep 60"},
			GracePeriod: 200 * time.Millisecond,
		})
		if err != nil {
			t.Fatal(err)
		}

		processes = append(processes, p)

		t.Cleanup(func() {
			// Errors are intentionally injected below.
			_ = p.Close()
		})
	}

	// Inject failures into two processes.
	for _, p := range processes[:2] {
		if err := p.PTY().Close(); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	if err := m.Shutdown(ctx); err != nil {
		t.Fatalf("unexpected shutdown error: %v", err)
	}

	for _, p := range processes {
		select {
		case <-p.Done():
		default:
			t.Errorf("process %s has not exited", p.Info().ID)
		}

		select {
		case <-p.CleanupSucceeded():
		default:
			t.Errorf(
				"process %s cleanup did not succeed",
				p.Info().ID,
			)
		}
	}

	if m.Count() != 0 {
		t.Fatal("registry contains cleaned processes")
	}
}

func TestManagerShutdownDeadline(t *testing.T) {
	m := NewManager()

	p, err := m.Start(context.Background(), Config{
		ID:          t.Name(),
		Binary:      "/bin/sh",
		Args:        []string{"-c", "exec sleep 60"},
		GracePeriod: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("process cleanup failed: %v", err)
		}
	})

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	err = m.Shutdown(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected shutdown result: %v", err)
	}

	// A cancelled shutdown must still prevent
	// new processes from being registered.
	_, err = m.Start(context.Background(), Config{
		ID:     "new-game",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})

	if !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("unexpected start result: %v", err)
	}
}

func TestManagerIDReuseAfterCleanup(t *testing.T) {
	m := newTestManager(t)

	cfg := Config{
		ID:     "reusable-game",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	}

	p, err := m.Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	// Process exited, but cleanup is still pending.
	_, err = m.Start(context.Background(), cfg)
	if !errors.Is(err, ErrProcessExists) {
		t.Fatalf("expected ErrProcessExists, got %v", err)
	}

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	waitForEmpty(t, m)

	// ID can now be reused.
	next, err := m.Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("failed to reuse process ID: %v", err)
	}

	if next == p {
		t.Fatal("manager returned the previous process")
	}

	if err := next.Close(); err != nil {
		t.Fatal(err)
	}

	waitForEmpty(t, m)
}

func TestManagerShutdownWithExitedProcess(t *testing.T) {
	m := newTestManager(t)

	p, err := m.Start(context.Background(), Config{
		ID:     "exited-game",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	if m.Count() != 1 {
		t.Fatal("exited process was prematurely deregistered")
	}

	select {
	case <-p.CleanupDone():
		t.Fatal("unexpected cleanup completion")
	default:
	}

	// Manager must clean up the exited process.
	if err := m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("shutdown did not complete process cleanup")
	}

	if _, err := p.PTY().Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("expected closed PTY, got %v", err)
	}

	if count := m.Count(); count != 0 {
		t.Fatalf(
			"shutdown returned with %d registered processes",
			count,
		)
	}

	if len(m.List()) != 0 {
		t.Fatal("registry not empty after shutdown")
	}
}

func TestManagerConcurrentCleanup(t *testing.T) {
	m := newTestManager(t)

	const players = 15

	processes := make([]*Process, 0, players)

	for i := 0; i < players; i++ {
		p, err := m.Start(
			context.Background(),
			testConfig(fmt.Sprintf("game-%d", i)),
		)
		if err != nil {
			t.Fatal(err)
		}

		processes = append(processes, p)
	}

	if m.Count() != players {
		t.Fatalf("expected %d registered processes", players)
	}

	var wg sync.WaitGroup

	for _, p := range processes {
		wg.Add(1)

		go func(p *Process) {
			defer wg.Done()

			if err := p.Close(); err != nil {
				t.Errorf("cleanup failed: %v", err)
			}
		}(p)
	}

	wg.Wait()

	waitForEmpty(t, m)

	if len(m.List()) != 0 {
		t.Fatal("registry contains stale process entries")
	}

	for _, p := range processes {
		select {
		case <-p.Done():
		default:
			t.Error("process was not reaped")
		}

		select {
		case <-p.CleanupDone():
		default:
			t.Error("process cleanup did not complete")
		}
	}
}

func TestManagerConcurrentShutdown(t *testing.T) {
	m := newTestManager(t)

	const players = 15
	const callers = 10

	processes := make([]*Process, 0, players)

	for i := 0; i < players; i++ {
		p, err := m.Start(
			context.Background(),
			testConfig(fmt.Sprintf("game-%d", i)),
		)
		if err != nil {
			t.Fatal(err)
		}

		processes = append(processes, p)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < callers; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			if err := m.Shutdown(ctx); err != nil {
				t.Errorf("shutdown failed: %v", err)
				return
			}

			if count := m.Count(); count != 0 {
				t.Errorf(
					"shutdown returned with %d registered processes",
					count,
				)
			}
		}()
	}

	close(start)
	wg.Wait()

	for _, p := range processes {
		select {
		case <-p.Done():
		default:
			t.Errorf("process %s survived shutdown", p.Info().ID)
		}

		select {
		case <-p.CleanupDone():
		default:
			t.Errorf("process %s not cleaned up", p.Info().ID)
		}
	}

	if len(m.List()) != 0 {
		t.Fatal("registry contains stale entries")
	}

	_, err := m.Start(
		context.Background(),
		testConfig("new-game"),
	)

	if !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("expected ErrManagerClosed, got %v", err)
	}
}

func TestManagerRepeatedShutdown(t *testing.T) {
	m := newTestManager(t)

	_, err := m.Start(
		context.Background(),
		testConfig("game-1"),
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	for i := 0; i < 100; i++ {
		if err := m.Shutdown(ctx); err != nil {
			t.Fatalf("shutdown iteration %d: %v", i, err)
		}

		if m.Count() != 0 {
			t.Fatal("registry not empty after shutdown")
		}
	}
}

func TestManagerRetainsUnreapedProcess(t *testing.T) {
	m := NewManager()

	p := &Process{
		done:             make(chan struct{}),
		cleanupDone:      make(chan struct{}),
		cleanupSucceeded: make(chan struct{}),
		info: Info{
			ID:           "pending-process",
			State:        StateStopping,
			CleanupState: CleanupPending,
		},
	}

	m.mu.Lock()
	m.processes[p.info.ID] = p
	m.mu.Unlock()

	watchDone := make(chan struct{})

	go func() {
		defer close(watchDone)
		m.watch(p.info.ID, p)
	}()

	// Simulate an unsuccessful cleanup attempt
	// while the OS process remains unreaped.
	p.setCleanupState(CleanupFailed)
	close(p.cleanupDone)

	select {
	case <-watchDone:
		t.Fatal("watcher finished before process exit")
	case <-time.After(50 * time.Millisecond):
	}

	if m.Count() != 1 {
		t.Fatal("unreaped process was deregistered")
	}

	// Simulate eventual process termination.
	p.mu.Lock()
	p.info.State = StateExited
	close(p.done)
	p.mu.Unlock()

	// Process exit alone must not release ownership
	// while resource cleanup remains unresolved.
	select {
	case <-watchDone:
		t.Fatal("watcher finished before successful cleanup")
	case <-time.After(50 * time.Millisecond):
	}

	if m.Count() != 1 {
		t.Fatal("process deregistered before successful cleanup")
	}

	// Simulate a successful cleanup retry.
	p.setCleanupState(CleanupRunning)
	p.setCleanupState(CleanupSucceeded)
	close(p.cleanupSucceeded)

	select {
	case <-watchDone:
	case <-time.After(3 * time.Second):
		t.Fatal("watcher did not finish after successful cleanup")
	}

	if m.Count() != 0 {
		t.Fatal("registry not empty after successful cleanup")
	}
}
