package process

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/shubhom/arcadeTTY/internal/resources"
)

const (
	defaultGracePeriod    = 3 * time.Second
	defaultCleanupTimeout = 3 * time.Second
)

type Process struct {
	mu sync.RWMutex

	info   Info
	result Result

	gracePeriod time.Duration

	done        chan struct{}
	cleanupDone chan struct{}

	stopOnce  sync.Once
	closeOnce sync.Once

	stopErr  error
	closeErr error

	cmd           *exec.Cmd
	master        *os.File
	resourceGroup resources.Group
}

// Start starts a process using the development resource
// controller. It is intended for development and testing.
func Start(ctx context.Context, cfg Config) (*Process, error) {
	return startWithController(
		ctx,
		cfg,
		resources.NewDevelopmentController(),
	)
}

func startWithController(
	ctx context.Context,
	cfg Config,
	controller resources.Controller,
) (*Process, error) {
	if cfg.ID == "" {
		return nil, fmt.Errorf("process ID is required")
	}

	if cfg.Binary == "" {
		return nil, fmt.Errorf("binary path is required")
	}

	if controller == nil {
		return nil, fmt.Errorf("resource controller is required")
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if cfg.GracePeriod <= 0 {
		cfg.GracePeriod = defaultGracePeriod
	}

	// Prepare the command without starting it.
	cmd := exec.Command(cfg.Binary, cfg.Args...)
	cmd.Dir = cfg.WorkingDir
	cmd.Env = cfg.Env

	// Allocate resources before executing the game.
	group, err := controller.Create(
		ctx,
		cfg.ID,
		resources.DefaultGameLimits(),
	)
	if err != nil {
		return nil, fmt.Errorf(
			"create process resource group: %w",
			err,
		)
	}

	if group == nil {
		return nil, fmt.Errorf(
			"resource controller returned a nil group",
		)
	}

	// Configure atomic resource placement.
	if err := group.Attach(cmd); err != nil {
		return nil, errors.Join(
			fmt.Errorf("attach process resource group: %w", err),
			closeStartupResourceGroup(group),
		)
	}

	if err := ctx.Err(); err != nil {
		return nil, errors.Join(
			err,
			closeStartupResourceGroup(group),
		)
	}

	p := &Process{
		cmd:           cmd,
		resourceGroup: group,
		gracePeriod:   cfg.GracePeriod,
		done:          make(chan struct{}),
		cleanupDone:   make(chan struct{}),
		info: Info{
			ID:           cfg.ID,
			State:        StateStarting,
			CleanupState: CleanupPending,
			ExitCode:     -1,
		},
	}

	master, err := startPTY(cmd, cfg.Rows, cfg.Cols)
	if err != nil {
		return nil, errors.Join(
			err,
			closeStartupResourceGroup(group),
		)
	}

	p.master = master
	p.info.PID = cmd.Process.Pid
	p.info.State = StateRunning
	p.info.StartedAt = time.Now()

	go p.reap()
	go p.watchContext(ctx)

	return p, nil
}

func closeStartupResourceGroup(group resources.Group) error {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		defaultCleanupTimeout,
	)
	defer cancel()

	if err := group.Close(ctx); err != nil {
		return fmt.Errorf(
			"rollback process resource group: %w",
			err,
		)
	}

	return nil
}

func (p *Process) reap() {
	err := p.cmd.Wait()

	p.mu.Lock()

	p.info.ExitedAt = time.Now()
	p.info.State = StateExited

	if p.cmd.ProcessState != nil {
		p.info.ExitCode = p.cmd.ProcessState.ExitCode()
	}

	p.result = Result{
		ExitCode: p.info.ExitCode,
		Duration: p.info.ExitedAt.Sub(p.info.StartedAt),
		Err:      err,
	}

	close(p.done)

	p.mu.Unlock()
}

func (p *Process) watchContext(ctx context.Context) {
	select {
	case <-ctx.Done():
		if err := p.Stop(); err != nil {
			slog.Warn(
				"context-triggered process termination reported an error",
				"process_id", p.Info().ID,
				"pid", p.Info().PID,
				"error", err,
			)
		}

	case <-p.done:
		return
	}
}

func (p *Process) Stop() error {
	p.stopOnce.Do(func() {
		defer func() {
			p.stopErr = errors.Join(
				p.stopErr,
				p.killResourceGroup(),
			)
		}()
		p.mu.Lock()

		if p.info.State == StateExited {
			p.mu.Unlock()
			return
		}

		p.info.State = StateStopping
		p.mu.Unlock()

		termErr := p.signalGroup(syscall.SIGTERM)

		timer := time.NewTimer(p.gracePeriod)
		defer timer.Stop()

		select {
		case <-p.done:
			return

		case <-timer.C:
		}

		select {
		case <-p.done:
			return
		default:
		}

		killErr := p.signalGroup(syscall.SIGKILL)

		if killErr != nil {
			directErr := p.killDirect()

			if directErr != nil {
				p.stopErr = errors.Join(
					termErr,
					killErr,
					directErr,
				)
				return
			}
		}

		p.stopErr = errors.Join(termErr, killErr)
	})

	return p.stopErr
}

// Done returns a channel closed when the process is reaped.
func (p *Process) Done() <-chan struct{} {
	return p.done
}

// CleanupDone returns a channel closed when the
// process cleanup attempt has completed.
//
// It does not guarantee that cleanup succeeded.
// Call Close to retrieve the cleanup result.
func (p *Process) CleanupDone() <-chan struct{} {
	return p.cleanupDone
}

// Wait blocks until the process has exited.
func (p *Process) Wait() Result {
	<-p.done

	p.mu.RLock()
	defer p.mu.RUnlock()

	return p.result
}

func (p *Process) WaitContext(
	ctx context.Context,
) (Result, error) {
	select {
	case <-p.done:
		return p.Wait(), nil

	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
}

// Info returns a snapshot of the current process state.
func (p *Process) Info() Info {
	p.mu.RLock()
	defer p.mu.RUnlock()

	return p.info
}

// PTY returns the master terminal.
func (p *Process) PTY() *os.File {
	return p.master
}

// Resize updates the process terminal dimensions.
func (p *Process) Resize(rows, cols uint16) error {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.info.State != StateRunning {
		return fmt.Errorf("process is not running")
	}

	return resizePTY(p.master, rows, cols)
}

// Close terminates the process and releases its terminal
// and resource group.
//
// The caller should finish draining output before calling
// Close after a normal process exit.
func (p *Process) Close() error {
	p.closeOnce.Do(func() {
		p.setCleanupState(CleanupRunning)

		defer func() {
			if p.closeErr != nil {
				p.setCleanupState(CleanupFailed)
			} else {
				p.setCleanupState(CleanupSucceeded)
			}

			close(p.cleanupDone)
		}()

		stopErr := p.Stop()

		var terminalErr error

		if p.master != nil {
			terminalErr = p.master.Close()
		}

		// Release the resource group using an independent
		// context, even if the session has been cancelled.
		resourceCtx, resourceCancel := context.WithTimeout(
			context.Background(),
			defaultCleanupTimeout,
		)

		resourceErr := p.closeResourceGroup(resourceCtx)
		resourceCancel()

		// Always attempt to reap the main process, even
		// when resource cleanup has failed.
		waitCtx, waitCancel := context.WithTimeout(
			context.Background(),
			defaultCleanupTimeout,
		)
		defer waitCancel()

		_, waitErr := p.WaitContext(waitCtx)

		if waitErr != nil {
			p.closeErr = errors.Join(
				stopErr,
				terminalErr,
				resourceErr,
				fmt.Errorf(
					"wait for process %d during cleanup: %w",
					p.Info().PID,
					waitErr,
				),
			)

			return
		}

		if resourceErr != nil {
			p.closeErr = errors.Join(
				stopErr,
				terminalErr,
				resourceErr,
			)

			return
		}

		if stopErr != nil {
			slog.Warn(
				"process cleaned up despite termination errors",
				"process_id", p.Info().ID,
				"pid", p.Info().PID,
				"error", stopErr,
			)
		}

		p.closeErr = terminalErr
	})

	return p.closeErr
}

func (p *Process) signalGroup(signal syscall.Signal) error {
	p.mu.RLock()
	pid := p.info.PID
	state := p.info.State
	p.mu.RUnlock()

	if state == StateExited {
		return nil
	}

	if pid <= 0 {
		return fmt.Errorf("invalid process PID: %d", pid)
	}

	err := syscall.Kill(-pid, signal)

	if err == nil {
		return nil
	}

	if errors.Is(err, syscall.ESRCH) {
		return nil
	}

	return fmt.Errorf(
		"signal process group %d with %s: %w",
		pid,
		signal,
		err,
	)
}

func (p *Process) killDirect() error {
	err := p.cmd.Process.Kill()

	if err == nil || errors.Is(err, os.ErrProcessDone) {
		return nil
	}

	return fmt.Errorf(
		"kill process %d: %w",
		p.Info().PID,
		err,
	)
}

func (p *Process) killResourceGroup() error {
	if p.resourceGroup == nil {
		return nil
	}

	if err := p.resourceGroup.Kill(); err != nil {
		return fmt.Errorf(
			"kill process resource group %s: %w",
			p.Info().ID,
			err,
		)
	}

	return nil
}

func (p *Process) closeResourceGroup(ctx context.Context) error {
	if p.resourceGroup == nil {
		return nil
	}

	if err := p.resourceGroup.Close(ctx); err != nil {
		return fmt.Errorf(
			"close process resource group %s: %w",
			p.Info().ID,
			err,
		)
	}

	return nil
}

func (p *Process) setCleanupState(state CleanupState) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.info.CleanupState = state
}
