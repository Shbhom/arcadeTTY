package arcade

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/lifecycle"
	"github.com/shubhom/arcadeTTY/internal/process"
)

type resourceShutdownTransport struct{}

func (resourceShutdownTransport) Shutdown(context.Context) error {
	return nil
}

func (resourceShutdownTransport) Close() error {
	return nil
}

type shutdownManagerFunc func(context.Context) error

func (f shutdownManagerFunc) Shutdown(ctx context.Context) error {
	return f(ctx)
}

func TestShutdownManagedProcesses(t *testing.T) {
	manager := process.NewManager()

	p, err := manager.Start(
		context.Background(),
		process.Config{
			ID:          "shutdown-game",
			Binary:      "/bin/sleep",
			Args:        []string{"60"},
			GracePeriod: 100 * time.Millisecond,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	err = coordinatedShutdown(
		resourceShutdownTransport{},
		lifecycle.New(),
		lifecycle.New(),
		shutdownConfig{
			TotalTimeout:   3 * time.Second,
			GameTimeout:    time.Second,
			SessionTimeout: time.Second,
			ProcessManager: manager,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-p.Done():
	default:
		t.Fatal("managed process remains active")
	}

	select {
	case <-p.CleanupSucceeded():
	default:
		t.Fatal("process cleanup did not succeed")
	}

	if manager.Count() != 0 {
		t.Fatal("manager registry is not empty")
	}

	if _, err := manager.Start(
		context.Background(),
		process.Config{
			ID:     "new-game",
			Binary: "/bin/sh",
		},
	); !errors.Is(err, process.ErrManagerClosed) {
		t.Fatalf("unexpected admission result: %v", err)
	}
}

func TestShutdownResourceErrorPropagation(t *testing.T) {
	expectedErr := errors.New("process cleanup failed")

	games := lifecycle.New()
	sessions := lifecycle.New()

	release, err := games.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	manager := shutdownManagerFunc(
		func(ctx context.Context) error {
			defer release()

			if games.Context().Err() == nil {
				t.Error("games were not cancelled")
			}

			if sessions.Context().Err() != nil {
				t.Error("sessions cancelled prematurely")
			}

			return expectedErr
		},
	)

	err = coordinatedShutdown(
		resourceShutdownTransport{},
		games,
		sessions,
		shutdownConfig{
			TotalTimeout:   3 * time.Second,
			GameTimeout:    time.Second,
			SessionTimeout: time.Second,
			ProcessManager: manager,
		},
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("process cleanup error was lost: %v", err)
	}

	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("process and lifecycle shutdown were not coordinated")
	}
}
