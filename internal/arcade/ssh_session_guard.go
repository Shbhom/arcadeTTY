package arcade

import (
	"context"
	"net"
	"sync/atomic"
	"time"

	"charm.land/ssh"
	gossh "golang.org/x/crypto/ssh"
)

const (
	sshSessionPending uint32 = iota
	sshSessionStarted
	sshSessionExpired
)

const defaultSessionStartTimeout = 30 * time.Second

type sshSessionStateKey struct{}

type sshSessionState struct {
	phase         atomic.Uint32
	channelOpened atomic.Bool

	timer *time.Timer
	conn  net.Conn
}

func sessionConnectionCallback(
	timeout time.Duration,
) ssh.ConnCallback {
	return func(ctx ssh.Context, conn net.Conn) net.Conn {
		state := &sshSessionState{}

		// Share lifecycle state with the TCP connection registry.
		if tracked, ok := conn.(*limitedConn); ok {
			state = &tracked.sessionState
		}

		if state.phase.Load() != sshSessionPending {
			return nil
		}

		// Retain the transport for the bounded, post-admission expiry
		// fallback. Publish it before the session context becomes visible.
		state.conn = conn

		state.timer = time.AfterFunc(timeout, func() {
			if state.phase.CompareAndSwap(
				sshSessionPending,
				sshSessionExpired,
			) {
				_ = conn.Close()
			}
		})

		context.AfterFunc(ctx, func() {
			state.timer.Stop()
		})

		ctx.SetValue(sshSessionStateKey{}, state)

		return conn
	}
}

func getSSHSessionState(
	ctx ssh.Context,
) *sshSessionState {
	state, _ := ctx.Value(
		sshSessionStateKey{},
	).(*sshSessionState)

	return state
}

func singleSessionChannel(
	server *ssh.Server,
	conn *gossh.ServerConn,
	channel gossh.NewChannel,
	ctx ssh.Context,
) {
	state := getSSHSessionState(ctx)

	if state == nil ||
		state.phase.Load() == sshSessionExpired {
		_ = channel.Reject(
			gossh.Prohibited,
			"session admission unavailable",
		)
		return
	}

	if !state.channelOpened.CompareAndSwap(false, true) {
		_ = channel.Reject(
			gossh.Prohibited,
			"only one session channel is permitted",
		)
		return
	}

	// An arcade connection has no further purpose once
	// its only session channel has closed.
	defer conn.Close()

	ssh.DefaultSessionHandler(
		server,
		conn,
		channel,
		ctx,
	)
}

func (s *sshSessionState) start() bool {
	if !s.phase.CompareAndSwap(
		sshSessionPending,
		sshSessionStarted,
	) {
		return false
	}

	s.timer.Stop()

	return true
}
