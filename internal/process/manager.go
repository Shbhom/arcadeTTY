package process

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/shubhom/arcadeTTY/internal/resources"
)

var (
	ErrProcessExists     = errors.New("process already exists")
	ErrProcessNotFound   = errors.New("process not found")
	ErrManagerClosed     = errors.New("process manager is closed")
	ErrCleanupUnresolved = errors.New(
		"unresolved process cleanup blocks game admission",
	)
)

type Manager struct {
	mu sync.RWMutex

	processes       map[string]*Process
	closed          bool
	controller      resources.Controller
	retryDelays     []time.Duration
	shutdownStarted chan struct{}
}

// NewManager creates a manager for development and testing.
// It does not enforce operating-system resource limits.
func NewManager() *Manager {
	return &Manager{
		processes:       make(map[string]*Process),
		controller:      resources.NewDevelopmentController(),
		shutdownStarted: make(chan struct{}),
	}
}

func NewManagerWithController(
	controller resources.Controller,
) (*Manager, error) {
	return newManagerWithRecovery(controller, nil)
}

// NewManagerWithAutomaticRecovery creates a manager with
// bounded automatic retries for failed resource cleanup.
func NewManagerWithAutomaticRecovery(
	controller resources.Controller,
) (*Manager, error) {
	return newManagerWithRecovery(
		controller,
		[]time.Duration{
			time.Second,
			2 * time.Second,
			4 * time.Second,
		},
	)
}

func newManagerWithRecovery(
	controller resources.Controller,
	retryDelays []time.Duration,
) (*Manager, error) {
	if controller == nil {
		return nil, fmt.Errorf(
			"resource controller is required",
		)
	}

	for _, delay := range retryDelays {
		if delay <= 0 {
			return nil, fmt.Errorf(
				"cleanup retry delay must be positive",
			)
		}
	}

	return &Manager{
		processes:       make(map[string]*Process),
		controller:      controller,
		retryDelays:     append([]time.Duration(nil), retryDelays...),
		shutdownStarted: make(chan struct{}),
	}, nil
}

func (m *Manager) retryFailedCleanup(
	id string,
	p *Process,
) {
	if len(m.retryDelays) == 0 {
		return
	}

	for attempt, delay := range m.retryDelays {
		select {
		case <-p.CleanupSucceeded():
			return
		case <-m.shutdownStarted:
			return
		default:
		}

		timer := time.NewTimer(delay)

		select {
		case <-p.CleanupSucceeded():
			timer.Stop()
			return

		case <-m.shutdownStarted:
			timer.Stop()
			return

		case <-timer.C:
		}

		// Check again before starting an attempt.
		select {
		case <-p.CleanupSucceeded():
			return
		case <-m.shutdownStarted:
			return
		default:
		}

		err := p.RetryCleanup()

		if err == nil {
			slog.Info(
				"automatic process cleanup succeeded",
				"process_id", id,
				"attempt", attempt+1,
			)

			return
		}

		slog.Warn(
			"automatic process cleanup failed",
			"process_id", id,
			"attempt", attempt+1,
			"error", err,
		)
	}

	select {
	case <-p.CleanupSucceeded():
		return
	default:
	}

	slog.Error(
		"automatic cleanup retries exhausted",
		"process_id", id,
		"attempts", len(m.retryDelays),
	)
}

func (m *Manager) StartTracked(
	ctx context.Context,
	cfg Config,
) (*Process, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return nil, ErrManagerClosed
	}

	if _, exists := m.processes[cfg.ID]; exists {
		return nil, fmt.Errorf(
			"%w: %s", ErrProcessExists, cfg.ID,
		)
	}

	if m.hasUnresolvedCleanupLocked() {
		return nil, ErrCleanupUnresolved
	}

	p, err := startWithController(ctx, cfg, m.controller)

	// A non-nil process represents resources that
	// still require manager ownership, even when
	// startup itself failed.
	if p != nil {
		m.processes[cfg.ID] = p

		go m.watch(cfg.ID, p)
	}

	return p, err
}

func (m *Manager) Start(
	ctx context.Context,
	cfg Config,
) (*Process, error) {
	p, err := m.StartTracked(ctx, cfg)
	if err != nil {
		return nil, err
	}

	return p, nil
}

func (m *Manager) watch(id string, p *Process) {
	<-p.CleanupDone()

	m.retryFailedCleanup(id, p)

	<-p.Done()
	<-p.CleanupSucceeded()

	m.deregister(id, p)
}

func (m *Manager) deregister(id string, p *Process) {
	select {
	case <-p.Done():
	default:
		return
	}

	select {
	case <-p.CleanupDone():
	default:
		return
	}

	select {
	case <-p.CleanupSucceeded():
	default:
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if current, exists := m.processes[id]; exists {
		if current == p {
			delete(m.processes, id)
		}
	}
}

func (m *Manager) Get(id string) (*Process, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	p, exists := m.processes[id]

	return p, exists
}

func (m *Manager) List() []Info {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]Info, 0, len(m.processes))

	for _, p := range m.processes {
		result = append(result, p.Info())
	}

	return result
}

func (m *Manager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return len(m.processes)
}

func (m *Manager) RetryCleanup(id string) error {
	p, exists := m.Get(id)

	if !exists {
		return fmt.Errorf(
			"%w: %s",
			ErrProcessNotFound,
			id,
		)
	}

	if err := p.RetryCleanup(); err != nil {
		return fmt.Errorf(
			"retry cleanup process %s: %w",
			id,
			err,
		)
	}

	m.deregister(id, p)

	return nil
}

func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()

	if !m.closed {
		m.closed = true
		close(m.shutdownStarted)
	}

	processes := make([]*Process, 0, len(m.processes))

	for _, p := range m.processes {
		processes = append(processes, p)
	}

	m.mu.Unlock()

	results := make(chan error, len(processes))

	for _, p := range processes {
		go func(p *Process) {
			err := p.Close()

			if err != nil {
				err = fmt.Errorf(
					"cleanup process %s: %w",
					p.Info().ID,
					err,
				)
			} else {
				// Successful cleanup permits synchronous
				// deregistration.
				m.deregister(p.Info().ID, p)
			}

			results <- err
		}(p)
	}

	var shutdownErr error

	for range processes {
		select {
		case err := <-results:
			shutdownErr = errors.Join(shutdownErr, err)

		case <-ctx.Done():
			return errors.Join(
				shutdownErr,
				ctx.Err(),
			)
		}
	}

	return shutdownErr
}

// hasUnresolvedCleanupLocked reports whether an initial
// cleanup attempt has failed and remains unresolved.
//
// The caller must hold the manager lock.
func (m *Manager) hasUnresolvedCleanupLocked() bool {
	for _, p := range m.processes {
		select {
		case <-p.CleanupSucceeded():
			continue
		default:
		}

		select {
		case <-p.CleanupDone():
			return true
		default:
		}

		if p.Info().CleanupState == CleanupFailed {
			return true
		}
	}

	return false
}
