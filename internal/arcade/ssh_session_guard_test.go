package arcade

import (
	"errors"
	"net"
	"testing"
	"time"

	"charm.land/ssh"
	gossh "golang.org/x/crypto/ssh"
)

func TestSSHSessionGuard(t *testing.T) {
	const startTimeout = time.Second

	hostKey := newPolicyTestSigner(t)
	userKey := newPolicyTestSigner(t)

	finish := make(chan struct{})

	server := &ssh.Server{
		Handler: func(sess ssh.Session) {
			select {
			case <-finish:
			case <-sess.Context().Done():
			}
		},
	}

	server.AddHostKey(hostKey)

	if err := arcadeSSHPolicy(server); err != nil {
		t.Fatal(err)
	}

	server.ConnCallback = sessionConnectionCallback(
		startTimeout,
	)

	if err := ssh.AllocatePty()(server); err != nil {
		t.Fatal(err)
	}

	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	listener, err := newLimitedListener(raw, 8)
	if err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}

	done := make(chan struct{})

	go func() {
		defer close(done)
		_ = server.Serve(listener)
	}()

	t.Cleanup(func() {
		_ = server.Close()
		_ = listener.Close()

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("SSH server did not terminate")
		}

		listener.CloseConnections()
	})

	connect := func(t *testing.T) *gossh.Client {
		t.Helper()

		client, err := gossh.Dial(
			"tcp",
			listener.Addr().String(),
			&gossh.ClientConfig{
				User: "test-player",
				Auth: []gossh.AuthMethod{
					gossh.PublicKeys(userKey),
				},
				HostKeyCallback: gossh.FixedHostKey(
					hostKey.PublicKey(),
				),
				Timeout: 3 * time.Second,
			},
		)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			_ = client.Close()
		})

		return client
	}

	waitDisconnected := func(
		t *testing.T,
		client *gossh.Client,
	) {
		t.Helper()

		disconnected := make(chan struct{})

		go func() {
			defer close(disconnected)
			_ = client.Wait()
		}()

		select {
		case <-disconnected:
		case <-time.After(3 * time.Second):
			t.Fatal("connection was not terminated")
		}
	}

	requestPTY := func(
		t *testing.T,
		session *gossh.Session,
	) {
		t.Helper()

		if err := session.RequestPty(
			"xterm-256color",
			24,
			80,
			gossh.TerminalModes{},
		); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("authenticated without channel", func(t *testing.T) {
		client := connect(t)

		waitDisconnected(t, client)

		t.Log("unused authenticated connection terminated")
	})

	t.Run("PTY without shell", func(t *testing.T) {
		client := connect(t)

		session, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()

		requestPTY(t, session)

		waitDisconnected(t, client)

		t.Log("unused PTY connection terminated")
	})

	t.Run("second session channel rejected", func(t *testing.T) {
		client := connect(t)

		first, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		defer first.Close()

		second, err := client.NewSession()

		if err == nil {
			_ = second.Close()
			t.Fatal("second session channel accepted")
		}

		var channelErr *gossh.OpenChannelError

		if !errors.As(err, &channelErr) ||
			channelErr.Reason != gossh.Prohibited {
			t.Fatalf("unexpected channel error: %v", err)
		}

		t.Log("single-channel policy enforced")
	})

	t.Run("active session and graceful cleanup", func(t *testing.T) {
		client := connect(t)

		session, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()

		requestPTY(t, session)

		if err := session.Shell(); err != nil {
			t.Fatal(err)
		}

		// The active session must outlive its startup deadline.
		time.Sleep(startTimeout + 100*time.Millisecond)

		if _, _, err := client.SendRequest(
			"keepalive@openssh.com",
			true,
			nil,
		); err != nil {
			t.Fatalf("active connection terminated: %v", err)
		}

		t.Log("active shell survived session startup deadline")

		// Establish another authenticated connection without
		// starting a session.
		pending := connect(t)

		_ = listener.Close()

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("listener did not stop")
		}

		listener.ClosePendingConnections()

		waitDisconnected(t, pending)

		if _, _, err := client.SendRequest(
			"keepalive@openssh.com",
			true,
			nil,
		); err != nil {
			t.Fatalf("active connection affected by cleanup: %v", err)
		}

		t.Log("pending connection removed; active session unaffected")

		close(finish)

		if err := session.Wait(); err != nil {
			t.Fatal(err)
		}

		waitDisconnected(t, client)

		t.Log("connection terminated after session completion")
	})
}
