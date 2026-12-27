package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/resources"
)

type recordingResourceController struct {
	group     resources.Group
	createErr error

	createCalls int
	id          string
	limits      resources.Limits
}

func (c *recordingResourceController) Create(
	ctx context.Context,
	id string,
	limits resources.Limits,
) (resources.Group, error) {
	c.createCalls++
	c.id = id
	c.limits = limits

	if c.createErr != nil {
		return nil, c.createErr
	}

	return c.group, nil
}

type recordingResourceGroup struct {
	attachCalls int
	closeCalls  int

	attachedCommand *exec.Cmd
	attachedStarted bool

	attachErr       error
	closeErr        error
	onAttach        func()
	closeContextErr error
	killCalls       int
	killErr         error
	operations      []string
}

func (g *recordingResourceGroup) Kill() error {
	g.killCalls++

	g.operations = append(g.operations, "kill")

	return g.killErr
}

func (g *recordingResourceGroup) Attach(
	cmd *exec.Cmd,
) error {
	g.attachCalls++
	g.attachedCommand = cmd
	g.attachedStarted = cmd.Process != nil

	if g.onAttach != nil {
		g.onAttach()
	}

	return g.attachErr
}

func (g *recordingResourceGroup) Close(
	ctx context.Context,
) error {
	g.closeCalls++
	g.closeContextErr = ctx.Err()

	g.operations = append(g.operations, "close")

	return g.closeErr
}

var _ resources.Controller = (*recordingResourceController)(nil)
var _ resources.Group = (*recordingResourceGroup)(nil)

func TestProcessResourcePlacement(t *testing.T) {
	group := &recordingResourceGroup{}

	controller := &recordingResourceController{
		group: group,
	}

	manager, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := manager.Start(ctx, Config{
		ID:     "resource-test",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}

		// Temporary explicit resource cleanup until
		// Process.Close integration in Step 5.5.5.
		// if err := closeStartupResourceGroup(group); err != nil {
		// 	t.Error(err)
		// }
	})

	result, err := p.WaitContext(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if result.Err != nil {
		t.Fatal(result.Err)
	}

	if controller.createCalls != 1 {
		t.Fatal("expected exactly one resource group creation")
	}

	if controller.id != "resource-test" {
		t.Fatalf("unexpected resource ID: %s", controller.id)
	}

	if controller.limits != resources.DefaultGameLimits() {
		t.Fatal("unexpected resource limits")
	}

	if group.attachCalls != 1 {
		t.Fatal("expected exactly one attachment")
	}

	if group.attachedStarted {
		t.Fatal("command was started before resource attachment")
	}

	if group.attachedCommand != p.cmd {
		t.Fatal("incorrect command attached")
	}

	if p.resourceGroup != group {
		t.Fatal("process did not retain its resource group")
	}
}

func TestProcessResourceCreationFailure(t *testing.T) {
	expectedErr := errors.New("resource creation failed")

	controller := &recordingResourceController{
		createErr: expectedErr,
	}

	manager, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	p, err := manager.Start(
		context.Background(),
		Config{
			ID:     "resource-test",
			Binary: "/bin/sh",
			Args:   []string{"-c", "exit 0"},
		},
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("unexpected error: %v", err)
	}

	if p != nil {
		t.Fatal("failed resource creation returned a process")
	}

	if manager.Count() != 0 {
		t.Fatal("failed process was registered")
	}
}

func TestProcessResourceAttachmentFailure(t *testing.T) {
	expectedErr := errors.New("resource attachment failed")

	group := &recordingResourceGroup{
		attachErr: expectedErr,
	}

	controller := &recordingResourceController{
		group: group,
	}

	manager, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	p, err := manager.Start(
		context.Background(),
		Config{
			ID:     "resource-test",
			Binary: "/bin/sh",
			Args:   []string{"-c", "exit 0"},
		},
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("unexpected error: %v", err)
	}

	if p != nil {
		t.Fatal("failed attachment returned a process")
	}

	if group.closeCalls != 1 {
		t.Fatal("resource group was not rolled back")
	}

	if group.attachedCommand.Process != nil {
		t.Fatal("command started despite attachment failure")
	}

	if manager.Count() != 0 {
		t.Fatal("failed process was registered")
	}
}

func TestProcessResourceFailedExecutable(t *testing.T) {
	dir := t.TempDir()

	nonExecutable := filepath.Join(dir, "non-executable")

	if err := os.WriteFile(
		nonExecutable,
		[]byte("#!/bin/sh\nexit 0\n"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		binary string
	}{
		{
			name:   "missing_binary",
			binary: filepath.Join(dir, "missing"),
		},
		{
			name:   "non_executable_binary",
			binary: nonExecutable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			group := &recordingResourceGroup{}

			controller := &recordingResourceController{
				group: group,
			}

			manager, err := NewManagerWithController(controller)
			if err != nil {
				t.Fatal(err)
			}

			p, err := manager.Start(
				context.Background(),
				Config{
					ID:     "failed-executable",
					Binary: tt.binary,
				},
			)

			if err == nil {
				t.Fatal("expected process startup failure")
			}

			if p != nil {
				_ = p.Close()
				t.Fatal("failed startup returned a process")
			}

			if controller.createCalls != 1 {
				t.Fatal("expected one resource allocation")
			}

			if group.attachCalls != 1 {
				t.Fatal("expected one resource attachment")
			}

			if group.closeCalls != 1 {
				t.Fatal("resource group was not rolled back")
			}

			if group.closeContextErr != nil {
				t.Fatal("rollback received an invalid context")
			}

			if group.attachedCommand.Process != nil {
				t.Fatal("unexpected started process")
			}

			if manager.Count() != 0 {
				t.Fatal("failed process was registered")
			}
		})
	}
}

func TestProcessResourceCancelledBeforeStartup(t *testing.T) {
	group := &recordingResourceGroup{}

	controller := &recordingResourceController{
		group: group,
	}

	manager, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	p, err := manager.Start(ctx, Config{
		ID:     "cancelled-game",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}

	if p != nil {
		t.Fatal("cancelled startup returned a process")
	}

	if controller.createCalls != 0 {
		t.Fatal("resources allocated after cancellation")
	}

	if group.attachCalls != 0 || group.closeCalls != 0 {
		t.Fatal("unexpected resource group operations")
	}

	if manager.Count() != 0 {
		t.Fatal("cancelled process was registered")
	}
}

func TestProcessResourceCancelledDuringAttachment(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	group := &recordingResourceGroup{
		onAttach: cancel,
	}

	controller := &recordingResourceController{
		group: group,
	}

	manager, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	p, err := manager.Start(ctx, Config{
		ID:     "cancelled-attachment",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}

	if p != nil {
		t.Fatal("cancelled startup returned a process")
	}

	if group.attachCalls != 1 {
		t.Fatal("expected one attachment")
	}

	if group.closeCalls != 1 {
		t.Fatal("resource group was not rolled back")
	}

	if group.closeContextErr != nil {
		t.Fatal("rollback inherited cancelled context")
	}

	if group.attachedCommand.Process != nil {
		t.Fatal("process started despite cancellation")
	}

	if manager.Count() != 0 {
		t.Fatal("cancelled process was registered")
	}
}

func TestProcessResourceKillAfterExit(t *testing.T) {
	group := &recordingResourceGroup{}

	controller := &recordingResourceController{
		group: group,
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := startWithController(
		ctx,
		Config{
			ID:     "resource-kill-after-exit",
			Binary: "/bin/sh",
			Args:   []string{"-c", "exit 0"},
		},
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}

		// if err := closeStartupResourceGroup(group); err != nil {
		// 	t.Error(err)
		// }
	})

	result, err := p.WaitContext(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if result.Err != nil {
		t.Fatal(result.Err)
	}

	if err := p.Stop(); err != nil {
		t.Fatal(err)
	}

	if group.killCalls != 1 {
		t.Fatalf(
			"expected one resource kill, got %d",
			group.killCalls,
		)
	}

	// Repeated termination must not kill the group again.
	for i := 0; i < 10; i++ {
		if err := p.Stop(); err != nil {
			t.Fatal(err)
		}
	}

	if group.killCalls != 1 {
		t.Fatal("resource group killed multiple times")
	}
}

func TestProcessResourceConcurrentStop(t *testing.T) {
	group := &recordingResourceGroup{}

	controller := &recordingResourceController{
		group: group,
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := startWithController(
		ctx,
		Config{
			ID:          "resource-concurrent-stop",
			Binary:      "/bin/sleep",
			Args:        []string{"60"},
			GracePeriod: 100 * time.Millisecond,
		},
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}

		// if err := closeStartupResourceGroup(group); err != nil {
		// 	t.Error(err)
		// }
	})

	var wg sync.WaitGroup

	for i := 0; i < 20; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			if err := p.Stop(); err != nil {
				t.Errorf("stop failed: %v", err)
			}
		}()
	}

	wg.Wait()

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	if group.killCalls != 1 {
		t.Fatalf(
			"expected one resource kill, got %d",
			group.killCalls,
		)
	}
}

func TestProcessResourceKillFailure(t *testing.T) {
	expectedErr := errors.New("resource kill failed")

	group := &recordingResourceGroup{
		killErr: expectedErr,
	}

	controller := &recordingResourceController{
		group: group,
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := startWithController(
		ctx,
		Config{
			ID:     "resource-kill-failure",
			Binary: "/bin/sh",
			Args:   []string{"-c", "exit 0"},
		},
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}

		// if err := closeStartupResourceGroup(group); err != nil {
		// 	t.Error(err)
		// }
	})

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 10; i++ {
		if err := p.Stop(); !errors.Is(err, expectedErr) {
			t.Fatalf("unexpected termination error: %v", err)
		}
	}

	if group.killCalls != 1 {
		t.Fatal("unexpected number of resource kill attempts")
	}
}

func TestProcessResourceClose(t *testing.T) {
	group := &recordingResourceGroup{}

	controller := &recordingResourceController{
		group: group,
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := startWithController(
		ctx,
		Config{
			ID:     "resource-close",
			Binary: "/bin/sh",
			Args:   []string{"-c", "exit 0"},
		},
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	result, err := p.WaitContext(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if result.Err != nil {
		t.Fatal(result.Err)
	}

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	if group.killCalls != 1 {
		t.Fatalf(
			"expected one resource kill, got %d",
			group.killCalls,
		)
	}

	if group.closeCalls != 1 {
		t.Fatalf(
			"expected one resource close, got %d",
			group.closeCalls,
		)
	}

	if group.closeContextErr != nil {
		t.Fatal("resource cleanup received an invalid context")
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("cleanup completion was not published")
	}

	// Repeated cleanup must not repeat resource operations.
	for i := 0; i < 10; i++ {
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	}

	if group.killCalls != 1 || group.closeCalls != 1 {
		t.Fatal("resource cleanup executed multiple times")
	}
}

func TestProcessResourceCloseFailure(t *testing.T) {
	expectedErr := errors.New("resource cleanup failed")

	group := &recordingResourceGroup{
		closeErr: expectedErr,
	}

	controller := &recordingResourceController{
		group: group,
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := startWithController(
		ctx,
		Config{
			ID:     "resource-close-failure",
			Binary: "/bin/sh",
			Args:   []string{"-c", "exit 0"},
		},
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	if err := p.Close(); !errors.Is(err, expectedErr) {
		t.Fatalf("unexpected cleanup error: %v", err)
	}

	if group.closeCalls != 1 {
		t.Fatal("resource cleanup was not attempted")
	}

	select {
	case <-p.Done():
	default:
		t.Fatal("main process was not reaped")
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("cleanup attempt was not published")
	}

	// Current behaviour: repeated Close returns the
	// original cleanup error without retrying.
	for i := 0; i < 10; i++ {
		if err := p.Close(); !errors.Is(err, expectedErr) {
			t.Fatalf("cleanup error was lost: %v", err)
		}
	}

	if group.closeCalls != 1 {
		t.Fatal("unexpected resource cleanup retry")
	}
}

func TestProcessResourceCloseAfterCancellation(t *testing.T) {
	group := &recordingResourceGroup{}

	controller := &recordingResourceController{
		group: group,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	p, err := startWithController(
		ctx,
		Config{
			ID:          "resource-close-cancelled",
			Binary:      "/bin/sleep",
			Args:        []string{"60"},
			GracePeriod: 100 * time.Millisecond,
		},
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	cancel()

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	if group.killCalls != 1 {
		t.Fatal("resource termination was not executed exactly once")
	}

	if group.closeCalls != 1 {
		t.Fatal("resource cleanup was not executed exactly once")
	}

	if group.closeContextErr != nil {
		t.Fatal("resource cleanup inherited cancelled context")
	}

	select {
	case <-p.Done():
	default:
		t.Fatal("cancelled process was not reaped")
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("cleanup completion was not published")
	}
}

func TestProcessResourceConcurrentLifecycle(t *testing.T) {
	group := &recordingResourceGroup{}

	controller := &recordingResourceController{
		group: group,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	p, err := startWithController(
		ctx,
		Config{
			ID:          "resource-concurrent-lifecycle",
			Binary:      "/bin/sleep",
			Args:        []string{"60"},
			GracePeriod: 100 * time.Millisecond,
		},
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	var wg sync.WaitGroup

	start := make(chan struct{})

	for i := 0; i < 20; i++ {
		wg.Add(2)

		go func() {
			defer wg.Done()

			<-start

			if err := p.Stop(); err != nil {
				t.Errorf("stop failed: %v", err)
			}
		}()

		go func() {
			defer wg.Done()

			<-start

			if err := p.Close(); err != nil {
				t.Errorf("close failed: %v", err)
			}
		}()
	}

	wg.Add(1)

	go func() {
		defer wg.Done()

		<-start

		cancel()
	}()

	// Release all competing lifecycle operations.
	close(start)

	finished := make(chan struct{})

	go func() {
		wg.Wait()
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("concurrent lifecycle operations timed out")
	}

	if group.killCalls != 1 {
		t.Fatalf(
			"expected one resource kill, got %d",
			group.killCalls,
		)
	}

	if group.closeCalls != 1 {
		t.Fatalf(
			"expected one resource close, got %d",
			group.closeCalls,
		)
	}

	if group.closeContextErr != nil {
		t.Fatal("resource cleanup inherited cancelled context")
	}

	select {
	case <-p.Done():
	default:
		t.Fatal("process was not reaped")
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("cleanup completion was not published")
	}

	if p.Info().State != StateExited {
		t.Fatalf(
			"unexpected final process state: %v",
			p.Info().State,
		)
	}

	if !slices.Equal(
		group.operations,
		[]string{"kill", "close"},
	) {
		t.Fatalf(
			"unexpected resource operation order: %v",
			group.operations,
		)
	}
}

func TestProcessResourceConcurrentCloseFailure(t *testing.T) {
	expectedErr := errors.New("resource cleanup failed")

	group := &recordingResourceGroup{
		closeErr: expectedErr,
	}

	controller := &recordingResourceController{
		group: group,
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := startWithController(
		ctx,
		Config{
			ID:     "resource-concurrent-close-failure",
			Binary: "/bin/sh",
			Args:   []string{"-c", "exit 0"},
		},
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup

	start := make(chan struct{})

	for i := 0; i < 20; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			if err := p.Close(); !errors.Is(err, expectedErr) {
				t.Errorf(
					"unexpected cleanup error: %v",
					err,
				)
			}
		}()
	}

	close(start)

	wg.Wait()

	if group.killCalls != 1 {
		t.Fatalf(
			"expected one resource kill, got %d",
			group.killCalls,
		)
	}

	if group.closeCalls != 1 {
		t.Fatalf(
			"expected one resource close, got %d",
			group.closeCalls,
		)
	}

	if !slices.Equal(
		group.operations,
		[]string{"kill", "close"},
	) {
		t.Fatalf(
			"unexpected resource operation order: %v",
			group.operations,
		)
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("cleanup attempt was not published")
	}
}

func TestProcessResourceCleanupState(t *testing.T) {
	tests := []struct {
		name     string
		closeErr error
		want     CleanupState
	}{
		{
			name: "successful cleanup",
			want: CleanupSucceeded,
		},
		{
			name:     "failed cleanup",
			closeErr: errors.New("resource cleanup failed"),
			want:     CleanupFailed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			group := &recordingResourceGroup{
				closeErr: tt.closeErr,
			}

			controller := &recordingResourceController{
				group: group,
			}

			ctx, cancel := context.WithTimeout(
				context.Background(),
				5*time.Second,
			)
			defer cancel()

			p, err := startWithController(
				ctx,
				Config{
					ID:     "cleanup-state-test",
					Binary: "/bin/sh",
					Args:   []string{"-c", "exit 0"},
				},
				controller,
			)
			if err != nil {
				t.Fatal(err)
			}

			t.Cleanup(func() {
				_ = p.Close()
			})

			if got := p.Info().CleanupState; got != CleanupPending {
				t.Fatalf(
					"initial cleanup state: got %q, want %q",
					got,
					CleanupPending,
				)
			}

			if _, err := p.WaitContext(ctx); err != nil {
				t.Fatal(err)
			}

			// Process exit must not imply resource cleanup.
			info := p.Info()

			if info.State != StateExited {
				t.Fatalf("unexpected process state: %q", info.State)
			}

			if info.CleanupState != CleanupPending {
				t.Fatalf(
					"cleanup state after exit: %q",
					info.CleanupState,
				)
			}

			err = p.Close()

			if !errors.Is(err, tt.closeErr) {
				t.Fatalf(
					"unexpected cleanup result: %v",
					err,
				)
			}

			select {
			case <-p.CleanupDone():
			default:
				t.Fatal("cleanup completion was not published")
			}

			info = p.Info()

			if info.CleanupState != tt.want {
				t.Fatalf(
					"final cleanup state: got %q, want %q",
					info.CleanupState,
					tt.want,
				)
			}

			if info.State != StateExited {
				t.Fatalf(
					"cleanup changed process state: %q",
					info.State,
				)
			}

			// Repeated Close calls must preserve the
			// existing cleanup result and state.
			for i := 0; i < 10; i++ {
				if err := p.Close(); !errors.Is(err, tt.closeErr) {
					t.Fatalf("repeated cleanup: %v", err)
				}

				if got := p.Info().CleanupState; got != tt.want {
					t.Fatalf("cleanup state changed: %q", got)
				}
			}

			if group.closeCalls != 1 {
				t.Fatalf(
					"expected one cleanup attempt, got %d",
					group.closeCalls,
				)
			}
		})
	}
}

func TestProcessResourceCleanupRetry(t *testing.T) {
	cleanupErr := errors.New("temporary resource cleanup failure")

	group := &recordingResourceGroup{
		closeErr: cleanupErr,
	}

	controller := &recordingResourceController{
		group: group,
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := startWithController(
		ctx,
		Config{
			ID:     "cleanup-retry-test",
			Binary: "/bin/sh",
			Args:   []string{"-c", "exit 0"},
		},
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	// Initial cleanup fails.
	if err := p.Close(); !errors.Is(err, cleanupErr) {
		t.Fatalf("expected cleanup failure, got %v", err)
	}

	if got := p.Info().CleanupState; got != CleanupFailed {
		t.Fatalf("unexpected cleanup state: %q", got)
	}

	if group.killCalls != 1 || group.closeCalls != 1 {
		t.Fatalf(
			"unexpected initial calls: kill=%d close=%d",
			group.killCalls,
			group.closeCalls,
		)
	}

	// Ordinary Close must not initiate another attempt.
	for i := 0; i < 10; i++ {
		if err := p.Close(); !errors.Is(err, cleanupErr) {
			t.Fatalf("unexpected repeated Close result: %v", err)
		}
	}

	if group.closeCalls != 1 {
		t.Fatal("Close unexpectedly retried cleanup")
	}

	// An explicit retry fails while the fault persists.
	if err := p.RetryCleanup(); !errors.Is(err, cleanupErr) {
		t.Fatalf("expected retry failure, got %v", err)
	}

	if got := p.Info().CleanupState; got != CleanupFailed {
		t.Fatalf("unexpected state after failed retry: %q", got)
	}

	if group.closeCalls != 2 {
		t.Fatalf("expected two cleanup attempts, got %d", group.closeCalls)
	}

	// Simulate recovery from the temporary failure.
	group.closeErr = nil

	if err := p.RetryCleanup(); err != nil {
		t.Fatalf("cleanup recovery failed: %v", err)
	}

	if got := p.Info().CleanupState; got != CleanupSucceeded {
		t.Fatalf("unexpected recovered state: %q", got)
	}

	if group.closeCalls != 3 {
		t.Fatalf("expected three cleanup attempts, got %d", group.closeCalls)
	}

	// Successful cleanup must remain idempotent.
	for i := 0; i < 10; i++ {
		if err := p.Close(); err != nil {
			t.Fatalf("Close after recovery: %v", err)
		}

		if err := p.RetryCleanup(); err != nil {
			t.Fatalf("retry after recovery: %v", err)
		}
	}

	if group.killCalls != 1 {
		t.Fatalf("termination repeated %d times", group.killCalls)
	}

	if group.closeCalls != 3 {
		t.Fatalf("successful cleanup repeated: %d", group.closeCalls)
	}

	if p.PTY().Fd() != ^uintptr(0) {
		t.Fatal("PTY descriptor remains open")
	}
}

func TestProcessResourceConcurrentCleanupRetry(t *testing.T) {
	cleanupErr := errors.New("temporary cleanup failure")

	group := &recordingResourceGroup{
		closeErr: cleanupErr,
	}

	controller := &recordingResourceController{
		group: group,
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := startWithController(
		ctx,
		Config{
			ID:     "concurrent-cleanup-retry",
			Binary: "/bin/sh",
			Args:   []string{"-c", "exit 0"},
		},
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = p.Close()
	})

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	if err := p.Close(); !errors.Is(err, cleanupErr) {
		t.Fatalf("expected initial cleanup failure: %v", err)
	}

	// Remove the failure before starting concurrent callers.
	group.closeErr = nil

	const callers = 20

	var wg sync.WaitGroup

	start := make(chan struct{})
	results := make(chan error, callers)

	for i := 0; i < callers; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			results <- p.RetryCleanup()
		}()
	}

	close(start)

	wg.Wait()
	close(results)

	for err := range results {
		if err != nil {
			t.Errorf("concurrent retry failed: %v", err)
		}
	}

	if got := p.Info().CleanupState; got != CleanupSucceeded {
		t.Fatalf("unexpected final cleanup state: %q", got)
	}

	if group.killCalls != 1 {
		t.Fatalf("unexpected termination count: %d", group.killCalls)
	}

	if group.closeCalls != 2 {
		t.Fatalf(
			"expected initial attempt and one recovery attempt, got %d",
			group.closeCalls,
		)
	}

	if p.PTY().Fd() != ^uintptr(0) {
		t.Fatal("PTY descriptor remains open")
	}
}

func TestManagerResourceCleanupRetention(t *testing.T) {
	expectedErr := errors.New("resource cleanup failed")

	group := &recordingResourceGroup{
		closeErr: expectedErr,
	}

	controller := &recordingResourceController{
		group: group,
	}

	m, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	cfg := Config{
		ID:     "retained-game",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	}

	p, err := m.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		group.closeErr = nil
		_ = p.RetryCleanup()
	})

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	if err := p.Close(); !errors.Is(err, expectedErr) {
		t.Fatalf("unexpected cleanup error: %v", err)
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("initial cleanup attempt not published")
	}

	select {
	case <-p.CleanupSucceeded():
		t.Fatal("failed cleanup reported as successful")
	default:
	}

	// Even an explicit deregistration attempt
	// must not remove an unresolved process.
	m.deregister(cfg.ID, p)

	if m.Count() != 1 {
		t.Fatal("failed cleanup lost manager ownership")
	}

	registered, exists := m.Get(cfg.ID)

	if !exists || registered != p {
		t.Fatal("original process registration lost")
	}

	// Prevent reuse while resources remain unresolved.
	if _, err := m.Start(ctx, cfg); !errors.Is(
		err,
		ErrProcessExists,
	) {
		t.Fatalf("expected duplicate ID rejection: %v", err)
	}

	// A failed retry must preserve ownership.
	if err := m.RetryCleanup(cfg.ID); !errors.Is(
		err,
		expectedErr,
	) {
		t.Fatalf("unexpected retry result: %v", err)
	}

	if m.Count() != 1 {
		t.Fatal("failed retry lost manager ownership")
	}

	// Simulate recovery from the resource cleanup error.
	group.closeErr = nil

	if err := m.RetryCleanup(cfg.ID); err != nil {
		t.Fatal(err)
	}

	select {
	case <-p.CleanupSucceeded():
	default:
		t.Fatal("successful cleanup was not published")
	}

	if m.Count() != 0 {
		t.Fatal("successful cleanup retained registration")
	}
}

func TestManagerResourceShutdownRetention(t *testing.T) {
	expectedErr := errors.New("resource cleanup failed")

	group := &recordingResourceGroup{
		closeErr: expectedErr,
	}

	controller := &recordingResourceController{
		group: group,
	}

	m, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := m.Start(ctx, Config{
		ID:     "shutdown-game",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		group.closeErr = nil
		_ = p.RetryCleanup()
	})

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	if err := m.Shutdown(ctx); !errors.Is(
		err,
		expectedErr,
	) {
		t.Fatalf("unexpected shutdown result: %v", err)
	}

	if m.Count() != 1 {
		t.Fatal("shutdown discarded unresolved resources")
	}

	if _, exists := m.Get("shutdown-game"); !exists {
		t.Fatal("failed process was deregistered")
	}

	// Admission must remain closed.
	if _, err := m.Start(ctx, Config{
		ID:     "another-game",
		Binary: "/bin/sh",
	}); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("unexpected admission result: %v", err)
	}

	// Cleanup retries remain possible after shutdown.
	group.closeErr = nil

	if err := m.RetryCleanup("shutdown-game"); err != nil {
		t.Fatal(err)
	}

	if m.Count() != 0 {
		t.Fatal("recovered process remains registered")
	}

	if err := m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestProcessResourceRollbackFailure(t *testing.T) {
	attachErr := errors.New("attachment failed")
	rollbackErr := errors.New("resource rollback failed")

	group := &recordingResourceGroup{
		attachErr: attachErr,
		closeErr:  rollbackErr,
	}

	controller := &recordingResourceController{
		group: group,
	}

	p, err := startWithController(
		context.Background(),
		Config{
			ID:     "rollback-failure",
			Binary: "/bin/sh",
			Args:   []string{"-c", "exit 0"},
		},
		controller,
	)

	if p == nil {
		t.Fatal("failed rollback lost resource ownership")
	}

	t.Cleanup(func() {
		group.closeErr = nil
		_ = p.RetryCleanup()
	})

	if !errors.Is(err, attachErr) {
		t.Fatal("original startup error was lost")
	}

	if !errors.Is(err, rollbackErr) {
		t.Fatal("rollback error was lost")
	}

	if group.closeCalls != 1 {
		t.Fatal("rollback was not attempted exactly once")
	}

	if group.attachedCommand != nil &&
		group.attachedCommand.Process != nil {
		t.Fatal("command started despite attachment failure")
	}

	info := p.Info()

	if info.State != StateFailed {
		t.Fatal("unexpected process state")
	}

	if info.CleanupState != CleanupFailed {
		t.Fatal("cleanup failure was not recorded")
	}

	if info.PID != 0 {
		t.Fatal("failed startup reported an OS process")
	}

	select {
	case <-p.Done():
	default:
		t.Fatal("process completion was not published")
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("rollback completion was not published")
	}

	select {
	case <-p.CleanupSucceeded():
		t.Fatal("failed rollback reported success")
	default:
	}

	// Simulate successful recovery.
	group.closeErr = nil

	if err := p.RetryCleanup(); err != nil {
		t.Fatal(err)
	}

	select {
	case <-p.CleanupSucceeded():
	default:
		t.Fatal("rollback recovery was not published")
	}

	if group.closeCalls != 2 {
		t.Fatal("unexpected resource cleanup count")
	}

	if group.killCalls != 0 {
		t.Fatal("unexpected separate termination operation")
	}
}
