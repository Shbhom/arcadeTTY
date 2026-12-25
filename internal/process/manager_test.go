package process

import (
	"context"
	"errors"
	"fmt"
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

	t.Cleanup(p.Close)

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

	t.Cleanup(p.Close)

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

	t.Cleanup(p.Close)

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

			t.Cleanup(p.Close)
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

		t.Cleanup(p.Close)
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
