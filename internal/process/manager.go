package process

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var (
	ErrProcessExists   = errors.New("process already exists")
	ErrProcessNotFound = errors.New("process not found")
	ErrManagerClosed   = errors.New("process manager is closed")
)

type Manager struct {
	mu sync.RWMutex

	processes map[string]*Process
	closed    bool
}

func NewManager() *Manager {
	return &Manager{
		processes: make(map[string]*Process),
	}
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

	p, err := Start(ctx, cfg)
	if err != nil {
		return nil, err
	}

	m.processes[cfg.ID] = p

	go m.watch(cfg.ID, p)

	return p, nil
}

func (m *Manager) watch(id string, p *Process) {
	<-p.Done()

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
			"%w: %s", ErrProcessNotFound, id,
		)
	}

	p.Stop()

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

	var wg sync.WaitGroup

	for _, p := range processes {
		wg.Add(1)

		go func(p *Process) {
			defer wg.Done()

			p.Close()
		}(p)
	}

	done := make(chan struct{})

	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil

	case <-ctx.Done():
		return ctx.Err()
	}
}
