package process

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/shubhom/arcadeTTY/internal/resources"
)

var (
	ErrProcessExists   = errors.New("process already exists")
	ErrProcessNotFound = errors.New("process not found")
	ErrManagerClosed   = errors.New("process manager is closed")
)

type Manager struct {
	mu sync.RWMutex

	processes  map[string]*Process
	closed     bool
	controller resources.Controller
}

// NewManager creates a manager for development and testing.
// It does not enforce operating-system resource limits.
func NewManager() *Manager {
	return &Manager{
		processes:  make(map[string]*Process),
		controller: resources.NewDevelopmentController(),
	}
}

// NewManagerWithController creates a manager with an
// explicitly configured resource controller.
func NewManagerWithController(
	controller resources.Controller,
) (*Manager, error) {
	if controller == nil {
		return nil, fmt.Errorf(
			"resource controller is required",
		)
	}

	return &Manager{
		processes:  make(map[string]*Process),
		controller: controller,
	}, nil
}

func (m *Manager) Start(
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

	p, err := startWithController(ctx, cfg, m.controller)

	// A non-nil process represents resources that
	// still require manager ownership, even when
	// startup itself failed.
	if p != nil {
		m.processes[cfg.ID] = p

		go m.watch(cfg.ID, p)
	}

	if err != nil {
		return nil, err
	}

	return p, nil
}

func (m *Manager) watch(id string, p *Process) {
	<-p.Done()
	<-p.CleanupDone()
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

	m.closed = true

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
