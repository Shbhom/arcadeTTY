package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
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

func TestManagerAutomaticCleanup(t *testing.T) {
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
		if err := p.Close(); err != nil {
			t.Errorf("process cleanup failed: %v", err)
		}
	})

	select {
	case <-p.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("process did not exit")
	}

	waitForEmpty(t, m)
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

	waitForEmpty(t, m)

	_, err := m.Start(
		context.Background(),
		testConfig("new-game"),
	)

	if !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("expected ErrManagerClosed, got %v", err)
	}
}

func TestManagerShutdownErrorPropagation(t *testing.T) {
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

	err := m.Shutdown(ctx)

	if err == nil {
		t.Fatal("expected shutdown cleanup errors")
	}

	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("unexpected shutdown error: %v", err)
	}

	for _, id := range []string{"game-1", "game-2"} {
		if !strings.Contains(err.Error(), id) {
			t.Errorf("missing cleanup error for %s", id)
		}
	}

	// Every game must terminate, including the
	// one that did not encounter a cleanup error.
	for _, p := range processes {
		select {
		case <-p.Done():
		default:
			t.Errorf(
				"process %s has not exited",
				p.Info().ID,
			)
		}
	}

	t.Logf("combined shutdown errors: %v", err)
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
