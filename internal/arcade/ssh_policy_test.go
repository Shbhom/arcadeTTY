package arcade

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"charm.land/ssh"
	gossh "golang.org/x/crypto/ssh"
)

func newPolicyTestSigner(t *testing.T) gossh.Signer {
	t.Helper()

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	signer, err := gossh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}

	return signer
}

func TestSSHPolicy(t *testing.T) {
	hostKey := newPolicyTestSigner(t)
	userKey := newPolicyTestSigner(t)

	server := &ssh.Server{
		Handler: func(sess ssh.Session) {
			_, _ = io.WriteString(
				sess,
				gossh.FingerprintSHA256(sess.PublicKey()),
			)
		},
	}

	server.AddHostKey(hostKey)

	if err := arcadeSSHPolicy(server); err != nil {
		t.Fatal(err)
	}

	if err := ssh.AllocatePty()(server); err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)

	go func() {
		done <- server.Serve(listener)
	}()

	t.Cleanup(func() {
		_ = server.Close()
		_ = listener.Close()

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("SSH server did not terminate")
		}
	})

	connect := func(
		auth ...gossh.AuthMethod,
	) (*gossh.Client, error) {
		cfg := &gossh.ClientConfig{
			User:            "test-player",
			Auth:            auth,
			HostKeyCallback: gossh.FixedHostKey(hostKey.PublicKey()),
		}

		conn, err := net.DialTimeout(
			"tcp",
			listener.Addr().String(),
			3*time.Second,
		)
		if err != nil {
			return nil, err
		}

		if err := conn.SetDeadline(
			time.Now().Add(5 * time.Second),
		); err != nil {
			_ = conn.Close()
			return nil, err
		}

		clientConn, channels, requests, err :=
			gossh.NewClientConn(
				conn,
				listener.Addr().String(),
				cfg,
			)

		if err != nil {
			_ = conn.Close()
			return nil, err
		}

		return gossh.NewClient(
			clientConn,
			channels,
			requests,
		), nil
	}

	authTests := []struct {
		name string
		auth []gossh.AuthMethod
	}{
		{
			name: "anonymous authentication rejected",
		},
		{
			name: "password authentication rejected",
			auth: []gossh.AuthMethod{
				gossh.Password("test-password"),
			},
		},
		{
			name: "keyboard interactive rejected",
			auth: []gossh.AuthMethod{
				gossh.KeyboardInteractive(
					func(
						_, _ string,
						questions []string,
						_ []bool,
					) ([]string, error) {
						return make([]string, len(questions)), nil
					},
				),
			},
		},
	}

	for _, tt := range authTests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := connect(tt.auth...)

			if err == nil {
				_ = client.Close()
				t.Fatal("unexpected authentication success")
			}

			if !strings.Contains(
				err.Error(),
				"unable to authenticate",
			) {
				t.Fatalf("unexpected connection error: %v", err)
			}
		})
	}

	newClient := func(t *testing.T) *gossh.Client {
		t.Helper()

		client, err := connect(
			gossh.PublicKeys(userKey),
		)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			_ = client.Close()
		})

		return client
	}

	newSession := func(t *testing.T) *gossh.Session {
		t.Helper()

		session, err := newClient(t).NewSession()
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			_ = session.Close()
		})

		return session
	}

	requestPTY := func(t *testing.T, session *gossh.Session) {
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

	t.Run("authenticated interactive shell", func(t *testing.T) {
		session := newSession(t)

		var output bytes.Buffer
		session.Stdout = &output

		requestPTY(t, session)

		if err := session.Shell(); err != nil {
			t.Fatal(err)
		}

		if err := session.Wait(); err != nil {
			t.Fatal(err)
		}

		want := gossh.FingerprintSHA256(userKey.PublicKey())

		if strings.TrimSpace(output.String()) != want {
			t.Fatalf("unexpected authenticated identity: %q", output.String())
		}
	})

	t.Run("shell without PTY rejected", func(t *testing.T) {
		session := newSession(t)

		if err := session.Shell(); err == nil {
			t.Fatal("non-interactive shell accepted")
		}
	})

	t.Run("remote command rejected", func(t *testing.T) {
		session := newSession(t)

		if err := session.Start("true"); err == nil {
			t.Fatal("remote command accepted")
		}
	})

	t.Run("remote command with PTY rejected", func(t *testing.T) {
		session := newSession(t)
		requestPTY(t, session)

		if err := session.Start("true"); err == nil {
			t.Fatal("PTY remote command accepted")
		}
	})

	t.Run("empty exec request rejected", func(t *testing.T) {
		session := newSession(t)
		requestPTY(t, session)

		if err := session.Start(""); err == nil {
			t.Fatal("empty exec request accepted")
		}
	})

	t.Run("SFTP subsystem rejected", func(t *testing.T) {
		session := newSession(t)

		if err := session.RequestSubsystem("sftp"); err == nil {
			t.Fatal("SFTP subsystem accepted")
		}
	})

	t.Run("local forwarding rejected", func(t *testing.T) {
		client := newClient(t)

		payload := gossh.Marshal(struct {
			Host       string
			Port       uint32
			OriginHost string
			OriginPort uint32
		}{
			Host:       "127.0.0.1",
			Port:       1,
			OriginHost: "127.0.0.1",
			OriginPort: 12345,
		})

		channel, _, err := client.OpenChannel(
			"direct-tcpip",
			payload,
		)

		if err == nil {
			_ = channel.Close()
			t.Fatal("TCP forwarding accepted")
		}

		openErr, ok := err.(*gossh.OpenChannelError)
		if !ok ||
			(openErr.Reason != gossh.UnknownChannelType &&
				openErr.Reason != gossh.Prohibited) {
			t.Fatalf("unexpected forwarding error: %v", err)
		}
	})

	t.Run("reverse forwarding rejected", func(t *testing.T) {
		client := newClient(t)

		payload := gossh.Marshal(struct {
			Host string
			Port uint32
		}{
			Host: "127.0.0.1",
			Port: 0,
		})

		ok, _, err := client.SendRequest(
			"tcpip-forward",
			true,
			payload,
		)
		if err != nil {
			t.Fatal(err)
		}

		if ok {
			t.Fatal("reverse forwarding accepted")
		}
	})
}
