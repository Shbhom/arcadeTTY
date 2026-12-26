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

func TestBridgeLargeOutput(t *testing.T) {
	const outputSize = 1024 * 1024

	master, slave := openTestPTY(t)

	p := startTestProcess(t, `
		head -c 1048576 /dev/zero | tr '\000' 'A'
	`)

	bridge, err := NewBridge(slave, p)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- bridge.Run(ctx)
	}()

	received := readBridgeBytes(
		t,
		master,
		outputSize,
		5*time.Second,
	)

	expected := bytes.Repeat(
		[]byte{'A'},
		outputSize,
	)

	if !bytes.Equal(received, expected) {
		t.Fatal("received output does not match expected output")
	}

	if err := waitForBridgeExit(t, done); err != nil {
		t.Fatal(err)
	}

	if result := p.Wait(); result.Err != nil {
		t.Fatal(result.Err)
	}

	t.Logf(
		"successfully transferred %d bytes",
		len(received),
	)
}

func TestBridgeSlowReader(t *testing.T) {
	const outputSize = 1024 * 1024

	master, slave := openTestPTY(t)

	p := startTestProcess(t, `
		head -c 1048576 /dev/zero | tr '\000' 'B'
	`)

	bridge, err := NewBridge(slave, p)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- bridge.Run(ctx)
	}()

	// Simulate a client that temporarily stops reading.
	time.Sleep(200 * time.Millisecond)

	select {
	case err := <-done:
		t.Fatalf("bridge exited prematurely: %v", err)
	default:
	}

	// The game should still be blocked producing output.
	select {
	case <-p.Done():
		t.Fatal("game exited before client resumed reading")
	default:
	}

	received := readBridgeBytes(
		t,
		master,
		outputSize,
		5*time.Second,
	)

	expected := bytes.Repeat(
		[]byte{'B'},
		outputSize,
	)

	if !bytes.Equal(received, expected) {
		t.Fatal("output corrupted during backpressure")
	}

	if err := waitForBridgeExit(t, done); err != nil {
		t.Fatal(err)
	}

	if result := p.Wait(); result.Err != nil {
		t.Fatal(result.Err)
	}

	t.Logf(
		"recovered from slow reader; transferred %d bytes",
		len(received),
	)
}

func TestBridgeBackpressureCancellation(t *testing.T) {
	_, slave := openTestPTY(t)

	p := startTestProcess(t, `exec yes X`)

	bridge, err := NewBridge(slave, p)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- bridge.Run(ctx)
	}()

	// Allow output to accumulate.
	time.Sleep(200 * time.Millisecond)

	select {
	case err := <-done:
		t.Fatalf("bridge exited prematurely: %v", err)
	default:
	}

	started := time.Now()

	cancel()

	err = waitForBridgeExit(t, done)

	elapsed := time.Since(started)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected bridge error: %v", err)
	}

	if elapsed > 500*time.Millisecond {
		t.Fatalf(
			"bridge cancellation took too long: %s",
			elapsed,
		)
	}

	p.Close()

	t.Logf(
		"bridge cancelled under backpressure in %s",
		elapsed,
	)
}

func TestBridgeDrainTimeout(t *testing.T) {
	// Use a pipe to simulate an unresponsive client.
	// Nobody reads from the receiving end.
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	defer reader.Close()
	defer writer.Close()

	p := startTestProcess(t, `exit 0`)

	// Ensure the game has actually exited.
	select {
	case <-p.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("game did not exit")
	}

	// Create a simulated game-output channel.
	gameReader, gameWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	defer gameReader.Close()
	defer gameWriter.Close()

	sessionDescriptor, err := DuplicateDescriptor(writer)
	if err != nil {
		t.Fatal(err)
	}
	defer sessionDescriptor.Close()

	gameDescriptor, err := DuplicateDescriptor(gameReader)
	if err != nil {
		t.Fatal(err)
	}
	defer gameDescriptor.Close()

	sessionFD := sessionDescriptor.FD()
	gameFD := gameDescriptor.FD()

	restoreSession, err := enableNonBlocking(sessionFD)
	if err != nil {
		t.Fatal(err)
	}
	defer restoreSession()

	restoreGame, err := enableNonBlocking(gameFD)
	if err != nil {
		t.Fatal(err)
	}
	defer restoreGame()

	// Completely fill the simulated client's output pipe.
	payload := bytes.Repeat([]byte{'X'}, 4096)

	for {
		n, err := unix.Write(sessionFD, payload)

		if errors.Is(err, unix.EAGAIN) ||
			errors.Is(err, unix.EWOULDBLOCK) {
			break
		}

		if errors.Is(err, unix.EINTR) {
			continue
		}

		if err != nil {
			t.Fatal(err)
		}

		if n == 0 {
			t.Fatal("failed to fill output pipe")
		}
	}

	// Simulate undelivered output from the exited game.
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

	err = bridge.forward(ctx, sessionFD, gameFD)

	elapsed := time.Since(started)

	if err == nil {
		t.Fatal("expected output drain timeout")
	}

	if err.Error() != "game output drain timed out" {
		t.Fatalf("unexpected bridge error: %v", err)
	}

	if elapsed < drainTimeout {
		t.Fatalf("bridge exited too early: %s", elapsed)
	}

	if elapsed > drainTimeout+500*time.Millisecond {
		t.Fatalf("bridge exited too late: %s", elapsed)
	}

	t.Logf("output drain timed out after %s", elapsed)
}
