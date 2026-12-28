package arcade

import (
	"time"

	"charm.land/ssh"
)

// arcadeSSHPolicy restricts the SSH server to interactive
// arcade sessions authenticated using public keys.
func arcadeSSHPolicy(server *ssh.Server) error {
	server.PublicKeyHandler = publicKeyAuth
	server.PasswordHandler = nil
	server.KeyboardInteractiveHandler = nil

	server.LocalPortForwardingCallback = nil
	server.ReversePortForwardingCallback = nil

	server.EnableProxyProtocol = false

	server.HandshakeTimeout = 10 * time.Second

	server.ConnCallback = sessionConnectionCallback(
		defaultSessionStartTimeout,
	)

	server.ChannelHandlers = map[string]ssh.ChannelHandler{
		"session": singleSessionChannel,
	}

	server.RequestHandlers = map[string]ssh.RequestHandler{}
	server.SubsystemHandlers = map[string]ssh.SubsystemHandler{}

	server.SessionRequestCallback = allowArcadeSession

	return nil
}

func allowArcadeSession(
	sess ssh.Session,
	requestType string,
) bool {
	if requestType != "shell" {
		return false
	}

	if sess.PublicKey() == nil {
		return false
	}

	pty, _, accepted := sess.Pty()

	if !accepted ||
		sess.EmulatedPty() ||
		pty.Slave == nil {
		return false
	}

	state := getSSHSessionState(sess.Context())

	return state != nil && state.start()
}
