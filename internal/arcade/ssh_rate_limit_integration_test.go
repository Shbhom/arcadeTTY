package arcade

import (
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestSSHRateLimitIntegration(t *testing.T) {
	tests := []struct {
		name      string
		configure func(*sshConnectionLimits)
		holdOpen  bool
		refill    time.Duration
	}{
		{
			name: "source concurrency enforcement",
			configure: func(c *sshConnectionLimits) {
				c.SourceLimit = 2
			},
			holdOpen: true,
		},
		{
			name: "source rate enforcement",
			configure: func(c *sshConnectionLimits) {
				c.SourceRate = 2
				c.SourceBurst = 2
			},
			refill: 500 * time.Millisecond,
		},
		{
			name: "global rate enforcement",
			configure: func(c *sshConnectionLimits) {
				c.GlobalRate = 1
				c.GlobalBurst = 2
			},
			refill: time.Second,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := time.Now()
			var offset atomic.Int64

			config := testSSHConnectionLimits()
			tt.configure(&config)

			guard, err := newSSHConnectionGuard(
				config,
				func() time.Time {
					return base.Add(
						time.Duration(offset.Load()),
					)
				},
			)
			if err != nil {
				t.Fatal(err)
			}

			raw, err := net.Listen(
				"tcp",
				"127.0.0.1:0",
			)
			if err != nil {
				t.Fatal(err)
			}

			listener, err := newLimitedListener(raw, 8)
			if err != nil {
				_ = raw.Close()
				t.Fatal(err)
			}

			listener.guard = guard

			accepted := make(chan net.Conn, 8)
			done := make(chan struct{})

			go func() {
				defer close(done)

				for {
					conn, err := listener.Accept()
					if err != nil {
						return
					}

					accepted <- conn
				}
			}()

			t.Cleanup(func() {
				_ = listener.Close()

				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Error("listener did not terminate")
				}

				listener.CloseConnections()
			})

			dial := func() net.Conn {
				t.Helper()

				conn, err := net.DialTimeout(
					"tcp",
					listener.Addr().String(),
					time.Second,
				)
				if err != nil {
					t.Fatal(err)
				}

				t.Cleanup(func() {
					_ = conn.Close()
				})

				return conn
			}

			expectAccepted := func() net.Conn {
				t.Helper()

				_ = dial()

				select {
				case conn := <-accepted:
					return conn

				case <-time.After(2 * time.Second):
					t.Fatal("expected connection was rejected")
					return nil
				}
			}

			expectRejected := func() {
				t.Helper()

				conn := dial()
				defer conn.Close()

				if err := conn.SetReadDeadline(
					time.Now().Add(2 * time.Second),
				); err != nil {
					t.Fatal(err)
				}

				_, err := conn.Read(make([]byte, 1))

				if err == nil {
					t.Fatal("excess connection remains open")
				}

				var netErr net.Error

				if errors.As(err, &netErr) &&
					netErr.Timeout() {
					t.Fatal("excess connection was not closed")
				}

				select {
				case unexpected := <-accepted:
					_ = unexpected.Close()
					t.Fatal("rejected connection reached listener")

				default:
				}
			}

			first := expectAccepted()

			if !tt.holdOpen {
				_ = first.Close()
			}

			second := expectAccepted()

			if !tt.holdOpen {
				_ = second.Close()
			}

			expectRejected()

			t.Log("excess TCP connection rejected")

			if tt.holdOpen {
				_ = first.Close()
			} else {
				offset.Add(int64(tt.refill))
			}

			recovered := expectAccepted()

			t.Log("connection capacity recovered")

			if tt.holdOpen {
				expectRejected()
			}

			_ = first.Close()
			_ = second.Close()
			_ = recovered.Close()

			if count := listener.Count(); count != 0 {
				t.Fatalf(
					"connection registry not empty: %d",
					count,
				)
			}

			guard.mu.Lock()

			for key, source := range guard.sources {
				if source.active != 0 {
					t.Errorf(
						"source %s leaked %d connections",
						key,
						source.active,
					)
				}
			}

			guard.mu.Unlock()

			t.Log("connection ownership cleaned up")
		})
	}
}
