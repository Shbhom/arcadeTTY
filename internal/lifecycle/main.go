package lifecycle

import (
	"context"
	"errors"
	"sync"
)

var ErrShuttingDown = errors.New("server is shutting down")

type Lifecycle struct {
	mu           sync.Mutex
	ctx          context.Context
	cancel       context.CancelFunc
	shuttingDown bool

	active sync.WaitGroup

	shutdownOnce sync.Once
	done         chan struct{}
}

func New() *Lifecycle {
	ctx, cancel := context.WithCancel(context.Background())

	return &Lifecycle{
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
	}
}

func (l *Lifecycle) Context() context.Context {
	return l.ctx
}

func (l *Lifecycle) IsShuttingDown() bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.shuttingDown
}

func (l *Lifecycle) Acquire() (func(), error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.shuttingDown {
		return nil, ErrShuttingDown
	}

	l.active.Add(1)

	var once sync.Once

	release := func() {
		once.Do(func() {
			l.active.Done()
		})
	}

	return release, nil
}

func (l *Lifecycle) BeginShutdown() {
	l.shutdownOnce.Do(func() {
		l.CloseAdmission()

		l.cancel()

		go func() {
			l.active.Wait()
			close(l.done)
		}()
	})
}

func (l *Lifecycle) Wait(ctx context.Context) error {
	select {
	case <-l.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *Lifecycle) CloseAdmission() {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.shuttingDown = true
}
