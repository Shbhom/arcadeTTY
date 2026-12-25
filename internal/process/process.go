package process

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

const defaultGracePeriod = 3 * time.Second

type Process struct {
	mu sync.RWMutex

	cmd    *exec.Cmd
	master *os.File

	info   Info
	result Result

	gracePeriod time.Duration

	done      chan struct{}
	stopOnce  sync.Once
	closeOnce sync.Once
}

func Start(ctx context.Context, cfg Config) (*Process, error) {
	if cfg.ID == "" {
		return nil, fmt.Errorf("process ID is required")
	}

	if cfg.Binary == "" {
		return nil, fmt.Errorf("binary path is required")
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if cfg.GracePeriod <= 0 {
		cfg.GracePeriod = defaultGracePeriod
	}

	cmd := exec.Command(cfg.Binary, cfg.Args...)
	cmd.Dir = cfg.WorkingDir
	cmd.Env = cfg.Env

	p := &Process{
		cmd:         cmd,
		gracePeriod: cfg.GracePeriod,
		done:        make(chan struct{}),
		info: Info{
			ID:       cfg.ID,
			State:    StateStarting,
			ExitCode: -1,
		},
	}

	master, err := startPTY(cmd, cfg.Rows, cfg.Cols)
	if err != nil {
		return nil, err
	}

	p.master = master
	p.info.PID = cmd.Process.Pid
	p.info.State = StateRunning
	p.info.StartedAt = time.Now()

	go p.reap()
	go p.watchContext(ctx)

	return p, nil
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
		p.Stop()

	case <-p.done:
		return
	}
}

func (p *Process) Stop() {
	p.stopOnce.Do(func() {
		p.mu.Lock()

		if p.info.State == StateExited {
			p.mu.Unlock()
			return
		}

		p.info.State = StateStopping
		pid := p.info.PID

		p.mu.Unlock()

		// Negative PID targets the Unix process group.
		_ = syscall.Kill(-pid, syscall.SIGTERM)

		timer := time.NewTimer(p.gracePeriod)
		defer timer.Stop()

		select {
		case <-p.done:
			return

		case <-timer.C:
			select {
			case <-p.done:
				return
			default:
				_ = syscall.Kill(-pid, syscall.SIGKILL)
			}
		}
	})
}

// Done returns a channel closed when the process is reaped.
func (p *Process) Done() <-chan struct{} {
	return p.done
}

// Wait blocks until the process has exited.
func (p *Process) Wait() Result {
	<-p.done

	p.mu.RLock()
	defer p.mu.RUnlock()

	return p.result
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

// Close terminates the process and releases its PTY.
// The caller should finish draining output before calling
// Close after a normal process exit.
func (p *Process) Close() {
	p.closeOnce.Do(func() {
		p.Stop()
		p.Wait()

		if p.master != nil {
			_ = p.master.Close()
		}
	})
}
