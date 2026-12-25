package process

import (
	"bufio"
	"context"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestProcessNormalExit(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:     "normal-exit",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
		Rows:   24,
		Cols:   80,
	})

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(p.Close)

	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("process did not exit")
	}

	result := p.Wait()

	if result.Err != nil {
		t.Fatalf("unexpected error: %v", result.Err)
	}

	if result.ExitCode != 0 {
		t.Fatalf("expected exit code 0, got %d",
			result.ExitCode)
	}

	if p.Info().State != StateExited {
		t.Fatal("expected exited state")
	}
}

func TestProcessNonZeroExit(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:     "non-zero-exit",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 42"},
	})

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(p.Close)

	result := p.Wait()

	if result.ExitCode != 42 {
		t.Fatalf("expected exit code 42, got %d",
			result.ExitCode)
	}

	if result.Err == nil {
		t.Fatal("expected non-nil exit error")
	}
}

func TestProcessInvalidBinary(t *testing.T) {
	_, err := Start(context.Background(), Config{
		ID:     "invalid-binary",
		Binary: "/nonexistent/arcade-game",
	})

	if err == nil {
		t.Fatal("expected startup error")
	}
}

func TestProcessContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	p, err := Start(ctx, Config{
		ID:          "context-cancel",
		Binary:      "/bin/sleep",
		Args:        []string{"60"},
		GracePeriod: 500 * time.Millisecond,
	})

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(p.Close)

	cancel()

	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("process survived context cancellation")
	}

	if p.Info().State != StateExited {
		t.Fatal("expected exited state")
	}
}

func TestProcessResize(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:     "resize",
		Binary: "/bin/sleep",
		Args:   []string{"60"},
		Rows:   24,
		Cols:   80,
	})

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(p.Close)

	if err := p.Resize(40, 120); err != nil {
		t.Fatal(err)
	}

	size, err := pty.GetsizeFull(p.PTY())
	if err != nil {
		t.Fatal(err)
	}

	if size.Rows != 40 || size.Cols != 120 {
		t.Fatalf(
			"expected 40x120, got %dx%d",
			size.Rows,
			size.Cols,
		)
	}
}

func TestProcessForcedTermination(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:          "forced-termination",
		Binary:      "/bin/sh",
		Args:        []string{"-c", `trap '' TERM; printf 'READY\n'; while :; do sleep 1; done`},
		GracePeriod: 200 * time.Millisecond,
	})

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(p.Close)

	ready := make(chan error, 1)

	go func() {
		_, err := bufio.NewReader(p.PTY()).ReadString('\n')
		ready <- err
	}()

	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("process did not become ready")
	}

	started := time.Now()

	go p.Stop()

	select {
	case <-p.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("process survived forced termination")
	}

	elapsed := time.Since(started)

	if elapsed < 200*time.Millisecond {
		t.Fatalf("process exited before grace period: %v", elapsed)
	}

	result := p.Wait()

	exitErr, ok := result.Err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected exit error, got %v", result.Err)
	}

	status, ok := exitErr.Sys().(syscall.WaitStatus)

	if !ok || status.Signal() != syscall.SIGKILL {
		t.Fatal("expected process to be killed by SIGKILL")
	}
}
