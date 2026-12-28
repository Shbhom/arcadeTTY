package arcade

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"charm.land/ssh"
	"charm.land/wish/v2"

	"github.com/shubhom/arcadeTTY/internal/admission"
	"github.com/shubhom/arcadeTTY/internal/lifecycle"

	gossh "golang.org/x/crypto/ssh"
)

func TestSSHIdentityIntegration(t *testing.T) {
	identities, err := newSSHIdentityGate(1, 8)
	if err != nil {
		t.Fatal(err)
	}

	queue, err := admission.NewQueuedGate(1, 3)
	if err != nil {
		t.Fatal(err)
	}

	// Isolate the session lifecycle used by this test.
	previousLifecycle := sessionLifecycle
	sessionLifecycle = lifecycle.New()

	t.Cleanup(func() {
		sessionLifecycle = previousLifecycle
	})

	hostKey := newPolicyTestSigner(t)

	keyA := newPolicyTestSigner(t)
	keyB := newPolicyTestSigner(t)
	keyC := newPolicyTestSigner(t)

	finishA := make(chan struct{})
	finishB := make(chan struct{})
	finishC := make(chan struct{})

	finish := map[string]chan struct{}{
		gossh.FingerprintSHA256(keyA.PublicKey()): finishA,
		gossh.FingerprintSHA256(keyB.PublicKey()): finishB,
		gossh.FingerprintSHA256(keyC.PublicKey()): finishC,
	}

	handler := func(sess ssh.Session) {
		fingerprint := gossh.FingerprintSHA256(
			sess.PublicKey(),
		)

		_, _ = io.WriteString(
			sess,
			"TEST-ADMITTED\r\n",
		)

		select {
		case <-finish[fingerprint]:
		case <-sess.Context().Done():
		}
	}

	server := &ssh.Server{
		Handler: handler,
	}

	server.AddHostKey(hostKey)

	if err := arcadeSSHPolicy(server); err != nil {
		t.Fatal(err)
	}

	if err := ssh.AllocatePty()(server); err != nil {
		t.Fatal(err)
	}

	if err := wish.WithMiddleware(
		func(_ ssh.Handler) ssh.Handler {
			return handler
		},
		sessionAdmissionMiddleware(queue, 10*time.Second),
		identityAdmissionMiddleware(identities),
	)(server); err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen(
		"tcp",
		"127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})

	go func() {
		defer close(done)

		_ = server.Serve(listener)
	}()

	waitCount := func(want int) {
		t.Helper()

		deadline := time.Now().Add(3 * time.Second)

		for time.Now().Before(deadline) {
			if identities.Count() == want {
				return
			}

			time.Sleep(5 * time.Millisecond)
		}

		t.Errorf(
			"expected %d identity owners, got %d",
			want,
			identities.Count(),
		)
	}

	t.Cleanup(func() {
		identities.CloseAdmission()
		queue.CloseAdmission()

		_ = server.Close()
		_ = listener.Close()

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("SSH listener did not terminate")
		}

		waitCount(0)
	})

	type player struct {
		client  *gossh.Client
		session *gossh.Session
		output  *bufio.Reader
		stderr  *bytes.Buffer
	}

	connect := func(
		username string,
		signer gossh.Signer,
	) *player {
		t.Helper()

		raw, err := net.DialTimeout(
			"tcp",
			listener.Addr().String(),
			3*time.Second,
		)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			_ = raw.Close()
		})

		if err := raw.SetDeadline(
			time.Now().Add(8 * time.Second),
		); err != nil {
			t.Fatal(err)
		}

		cfg := &gossh.ClientConfig{
			User: username,
			Auth: []gossh.AuthMethod{
				gossh.PublicKeys(signer),
			},
			HostKeyCallback: gossh.FixedHostKey(
				hostKey.PublicKey(),
			),
		}

		conn, channels, requests, err :=
			gossh.NewClientConn(
				raw,
				listener.Addr().String(),
				cfg,
			)
		if err != nil {
			t.Fatal(err)
		}

		client := gossh.NewClient(
			conn,
			channels,
			requests,
		)

		t.Cleanup(func() {
			_ = client.Close()
		})

		session, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}

		output, err := session.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}

		stderr := &bytes.Buffer{}
		session.Stderr = stderr

		if err := session.RequestPty(
			"xterm-256color",
			24,
			80,
			gossh.TerminalModes{},
		); err != nil {
			t.Fatal(err)
		}

		if err := session.Shell(); err != nil {
			t.Fatal(err)
		}

		return &player{
			client:  client,
			session: session,
			output:  bufio.NewReader(output),
			stderr:  stderr,
		}
	}

	expectOutput := func(p *player, expected string) {
		t.Helper()

		for {
			line, err := p.output.ReadString('\n')

			if strings.Contains(line, expected) {
				return
			}

			if err != nil {
				t.Fatalf(
					"expected %q: %v; last output=%q",
					expected,
					err,
					line,
				)
			}
		}
	}

	expectRejected := func(p *player) {
		t.Helper()

		err := p.session.Wait()

		var exitErr *gossh.ExitError

		if !errors.As(err, &exitErr) ||
			exitErr.ExitStatus() != 1 {
			t.Fatalf(
				"expected identity rejection, got: %v",
				err,
			)
		}

		if !strings.Contains(
			p.stderr.String(),
			"session limit",
		) {
			t.Fatalf(
				"unexpected rejection: %q",
				p.stderr.String(),
			)
		}

		_ = p.client.Close()
	}

	// A occupies the only active player slot.
	a := connect("player-a", keyA)
	expectOutput(a, "TEST-ADMITTED")
	waitCount(1)

	// Changing the SSH username must not bypass identity limits.
	duplicateA := connect("different-username", keyA)
	expectRejected(duplicateA)
	waitCount(1)

	t.Log("duplicate active identity rejected")

	// B joins the waiting queue.
	b := connect("player-b", keyB)
	expectOutput(b, "position #1")
	waitCount(2)

	// B must not obtain an additional queue position.
	duplicateB := connect("another-username", keyB)
	expectRejected(duplicateB)
	waitCount(2)

	t.Log("duplicate queued identity rejected")

	// C must be position two, proving the duplicate did not
	// consume another waiting slot.
	c := connect("player-c", keyC)
	expectOutput(c, "position #2")
	waitCount(3)

	t.Log("queue position unaffected by duplicate identities")

	// Abruptly terminate B while waiting.
	_ = b.client.Close()
	waitCount(2)

	// B can reconnect, but must join behind C.
	b = connect("player-b", keyB)
	expectOutput(b, "position #2")
	waitCount(3)

	t.Log("queued disconnect released identity and queue ownership")

	// A exits normally.
	close(finishA)

	if err := a.session.Wait(); err != nil {
		t.Fatal(err)
	}

	expectOutput(c, "TEST-ADMITTED")
	waitCount(2)

	t.Log("FIFO ordering preserved after normal exit")

	// C disconnects abruptly from the active session.
	_ = c.client.Close()

	expectOutput(b, "TEST-ADMITTED")
	waitCount(1)

	t.Log("active disconnect transferred capacity")

	// Final player exits normally.
	close(finishB)

	if err := b.session.Wait(); err != nil {
		t.Fatal(err)
	}

	waitCount(0)

	t.Log("all identity ownership released")
}
