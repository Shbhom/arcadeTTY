package terminal

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestBridgeHangupPreservesOutput(t *testing.T) {
	master, slave := openTestPTY(t)

	p := startTestProcess(
		t,
		"head -c 16384 /dev/zero | tr '\\000' 'H'",
	)

	bridge, err := NewBridge(slave, p)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- bridge.Run(ctx)
	}()

	expected := bytes.Repeat([]byte("H"), 16384)

	actual := readBridgeBytes(
		t,
		master,
		len(expected),
		3*time.Second,
	)

	if !bytes.Equal(actual, expected) {
		t.Fatal("game output was corrupted or lost")
	}

	if err := waitForBridgeExit(t, done); err != nil {
		t.Fatalf("bridge failed: %v", err)
	}

	if result := p.Wait(); result.Err != nil {
		t.Fatalf("game failed: %v", result.Err)
	}

	t.Logf(
		"preserved all %d bytes of game output",
		len(actual),
	)
}

func TestBridgePrematureTerminalClosure(t *testing.T) {
	p := startTestProcess(t, "exec sleep 60")

	sessionReader, sessionWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	defer sessionReader.Close()
	defer sessionWriter.Close()

	gameReader, gameWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	defer gameReader.Close()

	// Simulate the game terminal closing while
	// the managed process is still running.
	if err := gameWriter.Close(); err != nil {
		t.Fatal(err)
	}

	session, err := DuplicateDescriptor(sessionWriter)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	game, err := DuplicateDescriptor(gameReader)
	if err != nil {
		t.Fatal(err)
	}
	defer game.Close()

	restoreSession, err := enableNonBlocking(session.FD())
	if err != nil {
		t.Fatal(err)
	}
	defer restoreSession()

	restoreGame, err := enableNonBlocking(game.FD())
	if err != nil {
		t.Fatal(err)
	}
	defer restoreGame()

	bridge := &Bridge{
		process: p,
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	started := time.Now()

	err = bridge.forward(
		ctx,
		session.FD(),
		game.FD(),
	)

	elapsed := time.Since(started)

	if err == nil {
		t.Fatal("expected premature terminal closure error")
	}

	if err.Error() != "game terminal closed before process exited" {
		t.Fatalf("unexpected bridge error: %v", err)
	}

	if elapsed < drainTimeout {
		t.Fatalf("bridge returned too early: %v", elapsed)
	}

	if elapsed > drainTimeout+500*time.Millisecond {
		t.Fatalf("bridge took too long: %v", elapsed)
	}

	select {
	case <-p.Done():
		t.Fatal("process unexpectedly exited")
	default:
	}

	t.Logf(
		"premature terminal closure detected after %v",
		elapsed,
	)
}

func TestBridgeHangupUnderBackpressure(t *testing.T) {
	p := startTestProcess(t, "exec sleep 60")

	sessionReader, sessionWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer sessionReader.Close()
	defer sessionWriter.Close()

	gameReader, gameWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer gameReader.Close()
	defer gameWriter.Close()

	session, err := DuplicateDescriptor(sessionWriter)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	game, err := DuplicateDescriptor(gameReader)
	if err != nil {
		t.Fatal(err)
	}
	defer game.Close()

	restoreSession, err := enableNonBlocking(session.FD())
	if err != nil {
		t.Fatal(err)
	}
	defer restoreSession()

	restoreGame, err := enableNonBlocking(game.FD())
	if err != nil {
		t.Fatal(err)
	}
	defer restoreGame()

	// Saturate the player's output pipe.
	chunk := bytes.Repeat([]byte("X"), 4096)

	for {
		_, err := unix.Write(session.FD(), chunk)

		if errors.Is(err, unix.EAGAIN) ||
			errors.Is(err, unix.EWOULDBLOCK) {
			break
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	// Fill any remaining pipe capacity.
	for {
		_, err := unix.Write(session.FD(), []byte("X"))

		if errors.Is(err, unix.EAGAIN) ||
			errors.Is(err, unix.EWOULDBLOCK) {
			break
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	// Simulate final game output followed by hangup.
	if _, err := gameWriter.Write([]byte("FINAL-OUTPUT")); err != nil {
		t.Fatal(err)
	}

	if err := gameWriter.Close(); err != nil {
		t.Fatal(err)
	}

	bridge := &Bridge{
		process: p,
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	started := time.Now()

	err = bridge.forward(
		ctx,
		session.FD(),
		game.FD(),
	)

	elapsed := time.Since(started)

	if err == nil {
		t.Fatal("expected bridge timeout")
	}

	switch err.Error() {
	case "game output drain timed out":
	case "game terminal closed before process exited":
	default:
		t.Fatalf("unexpected bridge error: %v", err)
	}

	if elapsed < drainTimeout {
		t.Fatalf("bridge returned too early: %v", elapsed)
	}

	if elapsed > drainTimeout+500*time.Millisecond {
		t.Fatalf("bridge took too long: %v", elapsed)
	}

	select {
	case <-p.Done():
		t.Fatal("process unexpectedly exited")
	default:
	}

	t.Logf(
		"hangup under backpressure handled after %v: %v",
		elapsed,
		err,
	)
}
