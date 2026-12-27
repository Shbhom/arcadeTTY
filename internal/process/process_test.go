package process

import (
	"bufio"
	"context"
	"errors"
	"os/exec"
	"sync"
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

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("process cleanup failed: %v", err)
		}
	})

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

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("process cleanup failed: %v", err)
		}
	})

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

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("process cleanup failed: %v", err)
		}
	})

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

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("process cleanup failed: %v", err)
		}
	})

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

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("process cleanup failed: %v", err)
		}
	})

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

func TestProcessWaitContext(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:     t.Name(),
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		2*time.Second,
	)
	defer cancel()

	result, err := p.WaitContext(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if result.ExitCode != 0 {
		t.Fatalf(
			"unexpected exit code: %d",
			result.ExitCode,
		)
	}

	if result.Err != nil {
		t.Fatal(result.Err)
	}
}

func TestProcessWaitContextTimeout(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:          t.Name(),
		Binary:      "/bin/sh",
		Args:        []string{"-c", "exec sleep 60"},
		GracePeriod: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		100*time.Millisecond,
	)
	defer cancel()

	_, err = p.WaitContext(ctx)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error: %v", err)
	}

	// Expiring the waiting deadline must not
	// terminate the process itself.
	select {
	case <-p.Done():
		t.Fatal("process exited unexpectedly")
	default:
	}

	p.Close()
}

func TestProcessWaitContextCancellation(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:          t.Name(),
		Binary:      "/bin/sh",
		Args:        []string{"-c", "exec sleep 60"},
		GracePeriod: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	_, err = p.WaitContext(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}

	select {
	case <-p.Done():
		t.Fatal("process exited unexpectedly")
	default:
	}
}

func TestProcessConcurrentClose(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:          t.Name(),
		Binary:      "/bin/sh",
		Args:        []string{"-c", "exec sleep 60"},
		GracePeriod: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	const callers = 50

	var wg sync.WaitGroup

	start := make(chan struct{})
	results := make(chan error, callers)

	for i := 0; i < callers; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			results <- p.Close()
		}()
	}

	close(start)

	wg.Wait()
	close(results)

	for err := range results {
		if err != nil {
			t.Errorf("concurrent cleanup failed: %v", err)
		}
	}

	select {
	case <-p.Done():
	default:
		t.Fatal("process has not exited")
	}

	if p.Info().State != StateExited {
		t.Fatalf(
			"unexpected process state: %s",
			p.Info().State,
		)
	}

	t.Logf(
		"all %d concurrent cleanup calls succeeded",
		callers,
	)
}

func TestProcessConcurrentStopAndClose(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:          t.Name(),
		Binary:      "/bin/sh",
		Args:        []string{"-c", "exec sleep 60"},
		GracePeriod: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	const callers = 50

	var wg sync.WaitGroup

	start := make(chan struct{})
	results := make(chan error, callers)

	for i := 0; i < callers; i++ {
		wg.Add(1)

		go func(index int) {
			defer wg.Done()

			<-start

			if index%2 == 0 {
				results <- p.Stop()
			} else {
				results <- p.Close()
			}
		}(i)
	}

	close(start)

	wg.Wait()
	close(results)

	for err := range results {
		if err != nil {
			t.Errorf("concurrent termination failed: %v", err)
		}
	}

	select {
	case <-p.Done():
	default:
		t.Fatal("process has not exited")
	}

	if p.Info().State != StateExited {
		t.Fatalf(
			"unexpected process state: %s",
			p.Info().State,
		)
	}

	t.Log("concurrent Stop and Close calls succeeded")
}

func TestProcessRepeatedClose(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:          t.Name(),
		Binary:      "/bin/sh",
		Args:        []string{"-c", "exec sleep 60"},
		GracePeriod: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 100; i++ {
		if err := p.Close(); err != nil {
			t.Fatalf(
				"cleanup attempt %d failed: %v",
				i+1,
				err,
			)
		}
	}

	select {
	case <-p.Done():
	default:
		t.Fatal("process has not exited")
	}

	t.Log("100 repeated cleanup calls succeeded")
}

func TestProcessCloseAlreadyClosedPTY(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:          t.Name(),
		Binary:      "/bin/sh",
		Args:        []string{"-c", "exec sleep 60"},
		GracePeriod: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	// Deliberately close the terminal before cleanup.
	if err := p.PTY().Close(); err != nil {
		t.Fatal(err)
	}

	if err := p.Close(); err != nil {
		t.Fatalf("unexpected cleanup error: %v", err)
	}

	select {
	case <-p.Done():
	default:
		t.Fatal("process has not exited")
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("cleanup completion was not published")
	}

	select {
	case <-p.CleanupSucceeded():
	default:
		t.Fatal("cleanup success was not published")
	}

	// Repeated cleanup must remain successful.
	for i := 0; i < 10; i++ {
		if err := p.Close(); err != nil {
			t.Fatalf("cleanup result changed: %v", err)
		}
	}
}

func TestCleanupDoneAfterNormalExit(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:     t.Name(),
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	result, err := p.WaitContext(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if result.Err != nil || result.ExitCode != 0 {
		t.Fatalf("unexpected process result: %+v", result)
	}

	// Process exit must not signal resource cleanup.
	select {
	case <-p.CleanupDone():
		t.Fatal("cleanup signaled before Close")
	default:
	}

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("cleanup not signaled after Close")
	}
}

func TestCleanupDoneAfterTermination(t *testing.T) {
	p, err := Start(context.Background(), Config{
		ID:          t.Name(),
		Binary:      "/bin/sleep",
		Args:        []string{"60"},
		GracePeriod: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	select {
	case <-p.CleanupDone():
		t.Fatal("running process reported cleanup")
	default:
	}

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case <-p.Done():
	default:
		t.Fatal("process was not reaped")
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("cleanup was not signaled")
	}
}

func TestCleanupDoneAfterCleanupError(t *testing.T) {
	expectedErr := errors.New("resource cleanup failed")

	group := &recordingResourceGroup{
		closeErr: expectedErr,
	}

	controller := &recordingResourceController{
		group: group,
	}

	p, err := startWithController(
		context.Background(),
		Config{
			ID:          t.Name(),
			Binary:      "/bin/sleep",
			Args:        []string{"60"},
			GracePeriod: 200 * time.Millisecond,
		},
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		group.closeErr = nil
		_ = p.RetryCleanup()
	})

	firstErr := p.Close()

	if !errors.Is(firstErr, expectedErr) {
		t.Fatalf("unexpected cleanup error: %v", firstErr)
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("cleanup error prevented completion signal")
	}

	select {
	case <-p.Done():
	default:
		t.Fatal("process was not reaped")
	}

	select {
	case <-p.CleanupSucceeded():
		t.Fatal("failed cleanup reported as successful")
	default:
	}

	// Repeated Close calls must preserve the error.
	for i := 0; i < 10; i++ {
		if err := p.Close(); err != firstErr {
			t.Fatalf("cleanup result changed: %v", err)
		}
	}

	if group.closeCalls != 1 {
		t.Fatal("repeated Close unexpectedly retried cleanup")
	}

	// Simulate successful resource recovery.
	group.closeErr = nil

	if err := p.RetryCleanup(); err != nil {
		t.Fatal(err)
	}

	select {
	case <-p.CleanupSucceeded():
	default:
		t.Fatal("successful recovery was not published")
	}

	if group.closeCalls != 2 {
		t.Fatal("unexpected resource cleanup count")
	}
}
