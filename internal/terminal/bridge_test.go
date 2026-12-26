package terminal

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/creack/pty"
	"github.com/shubhom/arcadeTTY/internal/process"
	"golang.org/x/sys/unix"
)

func startTestProcess(
	t *testing.T,
	script string,
) *process.Process {
	t.Helper()

	p, err := process.Start(
		context.Background(),
		process.Config{
			ID:          rand.Text(),
			Binary:      "/bin/sh",
			Args:        []string{"-c", script},
			GracePeriod: 200 * time.Millisecond,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("process cleanup failed: %v", err)
		}
	})

	return p
}

func TestBridgeOutput(t *testing.T) {
	master, slave := openTestPTY(t)

	p := startTestProcess(
		t,
		`printf 'HELLO-ARCADE\n'`,
	)

	bridge, err := NewBridge(slave, p)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	if err := bridge.Run(ctx); err != nil {
		t.Fatal(err)
	}

	fd := int(master.Fd())

	restore, err := enableNonBlocking(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer restore()

	buffer := make([]byte, 1024)

	n, err := unix.Read(fd, buffer)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Contains(
		buffer[:n],
		[]byte("HELLO-ARCADE"),
	) {
		t.Fatalf("unexpected output: %q", buffer[:n])
	}
}

func TestBridgeBidirectional(t *testing.T) {
	master, slave := openTestPTY(t)

	p := startTestProcess(
		t,
		`stty -echo; read value; printf 'RECEIVED:%s\n' "$value"`,
	)

	bridge, err := NewBridge(slave, p)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- bridge.Run(ctx)
	}()

	if _, err := master.WriteString("arcade\n"); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}

	case <-ctx.Done():
		t.Fatal("bridge did not finish")
	}

	fd := int(master.Fd())

	restore, err := enableNonBlocking(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer restore()

	buffer := make([]byte, 1024)

	n, err := unix.Read(fd, buffer)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Contains(
		buffer[:n],
		[]byte("RECEIVED:arcade"),
	) {
		t.Fatalf("unexpected output: %q", buffer[:n])
	}
}

func TestBridgeCancellation(t *testing.T) {
	_, slave := openTestPTY(t)

	p := startTestProcess(t, "sleep 60")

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

	time.Sleep(50 * time.Millisecond)

	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected error: %v", err)
		}

	case <-time.After(2 * time.Second):
		t.Fatal("bridge did not respond to cancellation")
	}
}

func TestBridgeRestoresTerminal(t *testing.T) {
	_, slave := openTestPTY(t)

	fd := int(slave.Fd())

	before, err := term.GetState(uintptr(fd))
	if err != nil {
		t.Fatal(err)
	}

	flagsBefore, err := unix.FcntlInt(
		uintptr(fd),
		unix.F_GETFL,
		0,
	)
	if err != nil {
		t.Fatal(err)
	}

	p := startTestProcess(t, "exit 0")

	bridge, err := NewBridge(slave, p)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	if err := bridge.Run(ctx); err != nil {
		t.Fatal(err)
	}

	after, err := term.GetState(uintptr(fd))
	if err != nil {
		t.Fatal(err)
	}

	if *before != *after {
		t.Fatal("terminal state was not restored")
	}

	flagsAfter, err := unix.FcntlInt(
		uintptr(fd),
		unix.F_GETFL,
		0,
	)
	if err != nil {
		t.Fatal(err)
	}

	if flagsBefore&unix.O_NONBLOCK !=
		flagsAfter&unix.O_NONBLOCK {
		t.Fatalf(
			"non-blocking flag was not restored: before=%#x after=%#x",
			flagsBefore,
			flagsAfter,
		)
	}
}

func TestBridgeResize(t *testing.T) {
	_, slave := openTestPTY(t)

	p := startTestProcess(t, "sleep 60")

	bridge, err := NewBridge(slave, p)
	if err != nil {
		t.Fatal(err)
	}

	err = pty.Setsize(slave, &pty.Winsize{
		Rows: 45,
		Cols: 150,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := bridge.SyncSize(); err != nil {
		t.Fatal(err)
	}

	size, err := pty.GetsizeFull(p.PTY())
	if err != nil {
		t.Fatal(err)
	}

	if size.Rows != 45 || size.Cols != 150 {
		t.Fatalf(
			"unexpected size: %dx%d",
			size.Rows,
			size.Cols,
		)
	}
}
