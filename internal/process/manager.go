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
	if err != nil {
		return nil, err
	}

	m.processes[cfg.ID] = p

	go m.watch(cfg.ID, p)

	return p, nil
}

func (m *Manager) watch(id string, p *Process) {
	<-p.Done()
	<-p.CleanupDone()

	m.deregister(id, p)
}

func (m *Manager) deregister(id string, p *Process) {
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

func (m *Manager) Stop(id string) error {
	p, exists := m.Get(id)

	if !exists {
		return fmt.Errorf(
			"%w: %s",
			ErrProcessNotFound,
			id,
		)
	}

	return p.Stop()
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

			// Deregister synchronously if the process
			// has been reaped and cleanup has completed.
			select {
			case <-p.Done():
				<-p.CleanupDone()
				m.deregister(p.Info().ID, p)
			default:
				// Process may still be alive after a
				// cleanup timeout. The watcher retains
				// responsibility for deregistration.
			}

			if err != nil {
				err = fmt.Errorf(
					"cleanup process %s: %w",
					p.Info().ID,
					err,
				)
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
