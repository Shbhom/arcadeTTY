package arcade

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"charm.land/ssh"
)

func TestSSHConnectionLimit(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	listener, err := newLimitedListener(raw, 2)
	if err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}

	accepted := make(chan net.Conn, 4)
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
		<-done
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

	waitAccepted := func() net.Conn {
		t.Helper()

		select {
		case conn := <-accepted:
			return conn

		case <-time.After(2 * time.Second):
			t.Fatal("connection was not accepted")
			return nil
		}
	}

	_ = dial()
	first := waitAccepted()

	_ = dial()
	second := waitAccepted()

	if count := listener.Count(); count != 2 {
		t.Fatalf("expected 2 connections, got %d", count)
	}

	excess := dial()

	if err := excess.SetReadDeadline(
		time.Now().Add(2 * time.Second),
	); err != nil {
		t.Fatal(err)
	}

	_, err = excess.Read(make([]byte, 1))

	if err == nil {
		t.Fatal("excess connection remains open")
	}

	var netErr net.Error

	if errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatal("excess connection was not immediately closed")
	}

	if count := listener.Count(); count != 2 {
		t.Fatalf("connection limit exceeded: %d", count)
	}

	t.Log("connection capacity enforced")

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	// Repeated close must not release additional capacity.
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	if count := listener.Count(); count != 1 {
		t.Fatalf("expected 1 remaining connection, got %d", count)
	}

	_ = dial()
	third := waitAccepted()

	if count := listener.Count(); count != 2 {
		t.Fatalf("released capacity was not reused: %d", count)
	}

	t.Log("released capacity successfully reused")

	_ = second.Close()
	_ = third.Close()

	if listener.Count() != 0 {
		t.Fatal("connection registry is not empty")
	}
}

func TestSSHHandshakeTimeout(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	listener, err := newLimitedListener(raw, 2)
	if err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}

	server := &ssh.Server{
		Handler: func(sess ssh.Session) {
			_, _ = io.WriteString(sess, "arcade")
		},
	}

	server.AddHostKey(newPolicyTestSigner(t))

	if err := arcadeSSHPolicy(server); err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}

	// Short timeout to keep the test fast.
	server.HandshakeTimeout = 250 * time.Millisecond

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

		listener.CloseConnections()
	})

	conn, err := net.DialTimeout(
		"tcp",
		listener.Addr().String(),
		time.Second,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if err := conn.SetReadDeadline(
		time.Now().Add(3 * time.Second),
	); err != nil {
		t.Fatal(err)
	}

	// Never send an SSH identification string.
	// The server must terminate the incomplete handshake.
	start := time.Now()

	_, err = io.Copy(io.Discard, conn)

	var netErr net.Error

	if errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatal("server did not enforce handshake timeout")
	}

	t.Logf(
		"incomplete handshake terminated after %s",
		time.Since(start),
	)

	deadline := time.Now().Add(2 * time.Second)

	for listener.Count() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	if listener.Count() != 0 {
		t.Fatal("handshake timeout leaked connection capacity")
	}

	t.Log("connection capacity recovered after handshake timeout")
}
