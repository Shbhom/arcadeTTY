package arcade

import (
	"errors"
	"net"
	"sync"
)

type limitedListener struct {
	net.Listener

	mu     sync.Mutex
	limit  int
	active map[*limitedConn]struct{}
	guard  *sshConnectionGuard
}

func newLimitedListener(
	listener net.Listener,
	limit int,
) (*limitedListener, error) {
	if listener == nil {
		return nil, errors.New("listener is required")
	}

	if limit <= 0 {
		return nil, errors.New("connection limit must be positive")
	}

	return &limitedListener{
		Listener: listener,
		limit:    limit,
		active:   make(map[*limitedConn]struct{}),
	}, nil
}

func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}

		l.mu.Lock()

		if len(l.active) >= l.limit {
			l.mu.Unlock()

			_ = conn.Close()
			continue
		}

		var releaseSource func()

		if l.guard != nil {
			var allowed bool

			releaseSource, allowed = l.guard.Acquire(
				conn.RemoteAddr(),
			)

			if !allowed {
				l.mu.Unlock()

				_ = conn.Close()
				continue
			}
		}

		tracked := &limitedConn{
			Conn:          conn,
			listener:      l,
			releaseSource: releaseSource,
		}

		l.active[tracked] = struct{}{}

		l.mu.Unlock()

		return tracked, nil
	}
}

func (l *limitedListener) Count() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	return len(l.active)
}

func (l *limitedListener) release(conn *limitedConn) {
	l.mu.Lock()
	defer l.mu.Unlock()

	delete(l.active, conn)
}

// CloseConnections forcibly closes remaining connections.
// Call after the listener and serving goroutine have stopped.
func (l *limitedListener) CloseConnections() {
	l.mu.Lock()

	connections := make([]*limitedConn, 0, len(l.active))

	for conn := range l.active {
		connections = append(connections, conn)
	}

	l.mu.Unlock()

	for _, conn := range connections {
		_ = conn.Close()
	}
}

type limitedConn struct {
	net.Conn

	listener      *limitedListener
	sessionState  sshSessionState
	releaseSource func()

	closeOnce sync.Once
	closeErr  error
}

func (c *limitedConn) Close() error {
	c.closeOnce.Do(func() {
		c.closeErr = c.Conn.Close()

		if c.releaseSource != nil {
			c.releaseSource()
		}

		c.listener.release(c)
	})

	return c.closeErr
}

// ClosePendingConnections closes connections that have not
// started an interactive shell.
//
// Active and queued sessions retain their connection ownership.
func (l *limitedListener) ClosePendingConnections() {
	l.mu.Lock()

	connections := make([]*limitedConn, 0, len(l.active))

	for conn := range l.active {
		connections = append(connections, conn)
	}

	l.mu.Unlock()

	for _, conn := range connections {
		if conn.sessionState.phase.CompareAndSwap(
			sshSessionPending,
			sshSessionExpired,
		) {
			_ = conn.Close()
		}
	}
}
