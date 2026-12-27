package arcade

import (
	"bufio"
	"context"
	"errors"
	"syscall"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/lifecycle"
	"github.com/shubhom/arcadeTTY/internal/process"
)

type mockShutdownTransport struct {
	shutdownFn func(context.Context) error
	closeFn    func() error
}

func (m *mockShutdownTransport) Shutdown(
	ctx context.Context,
) error {
	if m.shutdownFn != nil {
		return m.shutdownFn(ctx)
	}

	return nil
}

func (m *mockShutdownTransport) Close() error {
	if m.closeFn != nil {
		return m.closeFn()
	}

	return nil
}

func TestCoordinatedShutdownOrdering(t *testing.T) {
	games := lifecycle.New()
	sessions := lifecycle.New()

	releaseGame, err := games.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseGame()

	releaseSession, err := sessions.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSession()

	transport := &mockShutdownTransport{
		shutdownFn: func(ctx context.Context) error {
			return sessions.Wait(ctx)
		},
		closeFn: func() error {
			return errors.New("unexpected forced close")
		},
	}

	done := make(chan error, 1)

	go func() {
		done <- coordinatedShutdown(
			transport,
			games,
			sessions,
			shutdownConfig{
				TotalTimeout:   5 * time.Second,
				GameTimeout:    2 * time.Second,
				SessionTimeout: 2 * time.Second,
			},
		)
	}()

	// Wait until game cancellation begins.
	select {
	case <-games.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("game cancellation did not begin")
	}

	// Session must remain alive during game cleanup.
	select {
	case <-sessions.Context().Done():
		t.Fatal("session cancelled before game cleanup")
	case <-time.After(100 * time.Millisecond):
	}

	// Simulate completed game cleanup.
	releaseGame()

	// Session cancellation should now begin.
	select {
	case <-sessions.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("session cancellation did not begin")
	}

	// Shutdown must not finish while a session is active.
	select {
	case err := <-done:
		t.Fatalf("shutdown completed prematurely: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	// Simulate completed session cleanup.
	releaseSession()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdown failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown did not complete")
	}
}

func TestCoordinatedShutdownAdmission(t *testing.T) {
	games := lifecycle.New()
	sessions := lifecycle.New()

	releaseGame, err := games.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseGame()

	transport := &mockShutdownTransport{}

	done := make(chan error, 1)

	go func() {
		done <- coordinatedShutdown(
			transport,
			games,
			sessions,
			shutdownConfig{
				TotalTimeout:   5 * time.Second,
				GameTimeout:    2 * time.Second,
				SessionTimeout: 2 * time.Second,
			},
		)
	}()

	select {
	case <-games.Context().Done():
	case <-time.After(time.Second):
		t.Fatal("shutdown did not begin")
	}

	if release, err := games.Acquire(); err == nil {
		release()
		t.Fatal("new game admitted during shutdown")
	} else if !errors.Is(err, lifecycle.ErrShuttingDown) {
		t.Fatalf("unexpected game admission error: %v", err)
	}

	if release, err := sessions.Acquire(); err == nil {
		release()
		t.Fatal("new session admitted during shutdown")
	} else if !errors.Is(err, lifecycle.ErrShuttingDown) {
		t.Fatalf("unexpected session admission error: %v", err)
	}

	if err := sessions.Context().Err(); err != nil {
		t.Fatalf("session context cancelled prematurely: %v", err)
	}

	releaseGame()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdown failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown did not complete")
	}
}

func TestCoordinatedShutdownGameTimeout(t *testing.T) {
	games := lifecycle.New()
	sessions := lifecycle.New()

	releaseGame, err := games.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseGame()

	transport := &mockShutdownTransport{
		shutdownFn: func(ctx context.Context) error {
			return sessions.Wait(ctx)
		},
		closeFn: func() error {
			return errors.New("unexpected forced close")
		},
	}

	err = coordinatedShutdown(
		transport,
		games,
		sessions,
		shutdownConfig{
			TotalTimeout:   3 * time.Second,
			GameTimeout:    100 * time.Millisecond,
			SessionTimeout: time.Second,
		},
	)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected game timeout, got %v", err)
	}

	if !errors.Is(sessions.Context().Err(), context.Canceled) {
		t.Fatal("session cancellation did not occur")
	}

	releaseGame()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		time.Second,
	)
	defer cancel()

	if err := games.Wait(ctx); err != nil {
		t.Fatalf("game lifecycle did not finish: %v", err)
	}
}

func TestCoordinatedShutdownSessionTimeout(t *testing.T) {
	games := lifecycle.New()
	sessions := lifecycle.New()

	releaseSession, err := sessions.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSession()

	transport := &mockShutdownTransport{}

	err = coordinatedShutdown(
		transport,
		games,
		sessions,
		shutdownConfig{
			TotalTimeout:   3 * time.Second,
			GameTimeout:    time.Second,
			SessionTimeout: 100 * time.Millisecond,
		},
	)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected session timeout, got %v", err)
	}

	if !errors.Is(games.Context().Err(), context.Canceled) {
		t.Fatal("game cancellation did not occur")
	}

	if !errors.Is(sessions.Context().Err(), context.Canceled) {
		t.Fatal("session cancellation did not occur")
	}

	releaseSession()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		time.Second,
	)
	defer cancel()

	if err := sessions.Wait(ctx); err != nil {
		t.Fatalf("session lifecycle did not finish: %v", err)
	}
}

func TestCoordinatedShutdownForcedClose(t *testing.T) {
	games := lifecycle.New()
	sessions := lifecycle.New()

	closeCalls := 0

	transport := &mockShutdownTransport{
		shutdownFn: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		},
		closeFn: func() error {
			closeCalls++
			return nil
		},
	}

	err := coordinatedShutdown(
		transport,
		games,
		sessions,
		shutdownConfig{
			TotalTimeout:   200 * time.Millisecond,
			GameTimeout:    time.Second,
			SessionTimeout: time.Second,
		},
	)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected shutdown timeout, got %v", err)
	}

	if closeCalls != 1 {
		t.Fatalf(
			"expected exactly one forced close, got %d",
			closeCalls,
		)
	}
}

func TestCoordinatedShutdownErrorPropagation(t *testing.T) {
	games := lifecycle.New()
	sessions := lifecycle.New()

	shutdownErr := errors.New("SSH shutdown failed")
	closeErr := errors.New("SSH forced close failed")

	closeCalls := 0

	transport := &mockShutdownTransport{
		shutdownFn: func(ctx context.Context) error {
			return shutdownErr
		},
		closeFn: func() error {
			closeCalls++
			return closeErr
		},
	}

	err := coordinatedShutdown(
		transport,
		games,
		sessions,
		shutdownConfig{
			TotalTimeout:   3 * time.Second,
			GameTimeout:    time.Second,
			SessionTimeout: time.Second,
		},
	)

	if !errors.Is(err, shutdownErr) {
		t.Errorf("SSH shutdown error was lost: %v", err)
	}

	if !errors.Is(err, closeErr) {
		t.Errorf("SSH forced close error was lost: %v", err)
	}

	if closeCalls != 1 {
		t.Errorf(
			"expected exactly one forced close, got %d",
			closeCalls,
		)
	}
}

func TestShutdownWithActiveProcesses(t *testing.T) {
	app := lifecycle.New()
	manager := process.NewManager()

	t.Cleanup(func() {
		app.BeginShutdown()

		ctx, cancel := context.WithTimeout(
			context.Background(),
			5*time.Second,
		)
		defer cancel()

		if err := app.Wait(ctx); err != nil {
			t.Error(err)
		}
	})

	scripts := []struct {
		id     string
		script string
	}{
		{
			id:     "normal-game",
			script: "printf 'READY\\n'; exec sleep 60",
		},
		{
			id: "uncooperative-game",
			script: "trap '' TERM; printf 'READY\\n'; " +
				"while :; do sleep 1; done",
		},
	}

	processes := make([]*process.Process, 0, len(scripts))

	for _, script := range scripts {
		release, err := app.Acquire()
		if err != nil {
			t.Fatal(err)
		}

		p, err := manager.Start(
			app.Context(),
			process.Config{
				ID:          script.id,
				Binary:      "/bin/sh",
				Args:        []string{"-c", script.script},
				GracePeriod: 200 * time.Millisecond,
			},
		)
		if err != nil {
			release()
			t.Fatal(err)
		}

		processes = append(processes, p)

		go func(p *process.Process, release func()) {
			defer release()
			<-app.Context().Done()
			p.Close()
		}(p, release)

		ready := make(chan error, 1)

		go func(p *process.Process) {
			_, err := bufio.NewReader(p.PTY()).ReadString('\n')
			ready <- err
		}(p)

		select {
		case err := <-ready:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("process readiness timed out")
		}
	}

	if manager.Count() != 2 {
		t.Fatalf("expected 2 active processes")
	}

	started := time.Now()

	app.BeginShutdown()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	if err := app.Wait(ctx); err != nil {
		t.Fatal(err)
	}

	elapsed := time.Since(started)

	for _, p := range processes {
		info := p.Info()

		if info.State != process.StateExited {
			t.Errorf(
				"process %s did not exit: %s",
				info.ID,
				info.State,
			)
		}

		err := syscall.Kill(info.PID, 0)

		if !errors.Is(err, syscall.ESRCH) {
			t.Errorf(
				"expected process %d to be gone, got %v",
				info.PID,
				err,
			)
		}

		t.Logf(
			"process %s terminated: pid=%d exit=%d",
			info.ID,
			info.PID,
			info.ExitCode,
		)
	}

	if elapsed < 200*time.Millisecond {
		t.Error("forced termination grace period was not respected")
	}

	_, err := app.Acquire()

	if !errors.Is(err, lifecycle.ErrShuttingDown) {
		t.Fatalf("expected admission rejection, got %v", err)
	}

	t.Logf("shutdown completed in %s", elapsed)
}
