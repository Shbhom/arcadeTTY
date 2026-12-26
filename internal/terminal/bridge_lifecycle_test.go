package terminal

import (
	"bytes"
	"context"
	"errors"
	"os"
	"runtime"
	"runtime/pprof"
	"testing"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/shubhom/arcadeTTY/internal/testutil"
	"golang.org/x/sys/unix"
)

// waitForBridgeOutput waits until the bridge forwards
// the expected output to the session terminal.
func waitForBridgeOutput(
	t *testing.T,
	master *os.File,
	expected string,
) {
	t.Helper()

	d, err := DuplicateDescriptor(master)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	fd := d.FD()

	restore, err := enableNonBlocking(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer restore()

	deadline := time.Now().Add(3 * time.Second)

	var received bytes.Buffer
	buffer := make([]byte, 4096)

	for time.Now().Before(deadline) {
		fds := []unix.PollFd{
			{
				Fd:     int32(fd),
				Events: unix.POLLIN,
			},
		}

		_, err := unix.Poll(fds, 25)
		if err != nil {
			if retryable(err) {
				continue
			}
			t.Fatal(err)
		}

		if fds[0].Revents&unix.POLLIN == 0 {
			continue
		}

		n, err := unix.Read(fd, buffer)

		if n > 0 {
			received.Write(buffer[:n])
		}

		if bytes.Contains(
			received.Bytes(),
			[]byte(expected),
		) {
			return
		}

		if err != nil && !retryable(err) {
			t.Fatal(err)
		}
	}

	t.Fatalf(
		"timed out waiting for %q; received %q",
		expected,
		received.String(),
	)
}

// waitForBridgeExit waits for the bridge to finish.
func waitForBridgeExit(
	t *testing.T,
	done <-chan error,
) error {
	t.Helper()

	select {
	case err := <-done:
		return err

	case <-time.After(5 * time.Second):
		t.Fatal("bridge did not exit")
		return nil
	}
}

// descriptorFlags reads flags without calling os.File.Fd().
func descriptorFlags(
	t *testing.T,
	file *os.File,
) int {
	t.Helper()

	raw, err := file.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}

	var flags int
	var flagErr error

	err = raw.Control(func(fd uintptr) {
		flags, flagErr = unix.FcntlInt(
			fd,
			unix.F_GETFL,
			0,
		)
	})

	if err := errors.Join(err, flagErr); err != nil {
		t.Fatal(err)
	}

	return flags
}

func TestBridgeOriginalSessionClose(t *testing.T) {
	master, slave := openTestPTY(t)

	p := startTestProcess(
		t,
		`stty -echo
		printf 'READY\n'
		read value
		printf 'RECEIVED:%s\n' "$value"
		read finish`,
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

	waitForBridgeOutput(t, master, "READY")

	if err := slave.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := master.WriteString("arcade\n"); err != nil {
		t.Fatal(err)
	}

	// Verify output while the bridge still owns
	// the duplicated session descriptor.
	waitForBridgeOutput(
		t,
		master,
		"RECEIVED:arcade",
	)

	// Allow the game to exit normally.
	if _, err := master.WriteString("finish\n"); err != nil {
		t.Fatal(err)
	}

	if err := waitForBridgeExit(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestBridgeConcurrentProcessClose(t *testing.T) {
	master, slave := openTestPTY(t)

	p := startTestProcess(
		t,
		`printf 'READY\n'; exec sleep 60`,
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

	waitForBridgeOutput(t, master, "READY")

	closed := make(chan struct{})

	go func() {
		p.Close()
		close(closed)
	}()

	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("process cleanup timed out")
	}

	if err := waitForBridgeExit(t, done); err != nil {
		t.Fatalf("bridge failed during process closure: %v", err)
	}

	if p.Wait().Err == nil {
		t.Fatal("expected process termination")
	}
}

func TestBridgePartialInitialization(t *testing.T) {
	_, slave := openTestPTY(t)

	p := startTestProcess(t, "exec sleep 60")

	bridge, err := NewBridge(slave, p)
	if err != nil {
		t.Fatal(err)
	}

	flagsBefore := descriptorFlags(t, slave)

	// Force game descriptor acquisition to fail.
	p.Close()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	err = bridge.Run(ctx)

	if err == nil {
		t.Fatal("expected bridge initialization failure")
	}

	if !errors.Is(err, ErrDescriptorUnavailable) {
		t.Fatalf("unexpected initialization error: %v", err)
	}

	flagsAfter := descriptorFlags(t, slave)

	if flagsBefore != flagsAfter {
		t.Fatal("session flags changed after initialization failure")
	}
}

func TestBridgeCancellationRestoresFlags(t *testing.T) {
	master, slave := openTestPTY(t)

	p := startTestProcess(
		t,
		`printf 'READY\n'; exec sleep 60`,
	)

	sessionFD := int(slave.Fd())

	stateBefore, err := term.GetState(uintptr(sessionFD))
	if err != nil {
		t.Fatal(err)
	}

	sessionFlagsBefore := descriptorFlags(t, slave)
	gameFlagsBefore := descriptorFlags(t, p.PTY())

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

	waitForBridgeOutput(t, master, "READY")

	sessionFlagsDuring := descriptorFlags(t, slave)
	gameFlagsDuring := descriptorFlags(t, p.PTY())

	t.Logf(
		"flags during gameplay: session=%#x game=%#x",
		sessionFlagsDuring,
		gameFlagsDuring,
	)

	if sessionFlagsDuring&unix.O_NONBLOCK == 0 {
		t.Fatal("session terminal is not non-blocking")
	}

	if gameFlagsDuring&unix.O_NONBLOCK == 0 {
		t.Fatal("game terminal is not non-blocking")
	}

	// Request cancellation.
	cancel()

	// Wait for Run() and ALL deferred cleanup to finish.
	err = waitForBridgeExit(t, done)

	t.Logf("bridge returned: %v", err)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected bridge error: %v", err)
	}

	// Detect unexpected cleanup errors joined with cancellation.
	if err.Error() != context.Canceled.Error() {
		t.Fatalf("unexpected cleanup error: %v", err)
	}

	// Only inspect restored flags after Run() returns.
	sessionFlagsAfter := descriptorFlags(t, slave)
	gameFlagsAfter := descriptorFlags(t, p.PTY())

	t.Logf(
		"session flags: before=%#x after=%#x",
		sessionFlagsBefore,
		sessionFlagsAfter,
	)

	t.Logf(
		"game flags: before=%#x after=%#x",
		gameFlagsBefore,
		gameFlagsAfter,
	)

	// Verify restoration of the flag modified by the bridge.
	if sessionFlagsBefore&unix.O_NONBLOCK !=
		sessionFlagsAfter&unix.O_NONBLOCK {
		t.Error("session non-blocking flag was not restored")
	}

	if gameFlagsBefore&unix.O_NONBLOCK !=
		gameFlagsAfter&unix.O_NONBLOCK {
		t.Error("game non-blocking flag was not restored")
	}

	stateAfter, err := term.GetState(uintptr(sessionFD))
	if err != nil {
		t.Fatal(err)
	}

	if *stateBefore != *stateAfter {
		t.Fatal("session terminal state was not restored")
	}
}

func countOpenDescriptors(t *testing.T) int {
	t.Helper()

	// Linux.
	entries, err := os.ReadDir("/proc/self/fd")
	if err == nil {
		return len(entries)
	}

	// macOS.
	entries, err = os.ReadDir("/dev/fd")
	if err == nil {
		return len(entries)
	}

	t.Skip("descriptor enumeration is unavailable")

	return 0
}

func TestBridgeResourceLeaks(t *testing.T) {
	runCycle := func(t *testing.T) {
		_, slave := openTestPTY(t)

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

		// Exercise the partial initialization failure
		// path as well.
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}

		if err := bridge.Run(ctx); err == nil {
			t.Fatal("expected initialization failure")
		}
	}

	// Warm up runtime resources before taking the baseline.
	t.Run("warmup", runCycle)

	// Warm up runtime resources.
	for i := 0; i < 5; i++ {
		if !t.Run("warmup", runCycle) {
			t.Fatal("warmup failed")
		}
	}

	runtime.GC()

	before := testutil.Snapshot(t)

	const cycles = 100

	for i := 0; i < cycles; i++ {
		if !t.Run("cycle", runCycle) {
			t.Fatal("bridge execution cycle failed")
		}
	}

	settled := testutil.WaitUntil(
		3*time.Second,
		func() bool {
			return runtime.NumGoroutine() <= before.Goroutines
		},
	)

	runtime.GC()

	after := testutil.Snapshot(t)

	t.Logf("execution cycles: %d", cycles)

	t.Logf(
		"descriptors: before=%d after=%d delta=%d",
		before.Descriptors,
		after.Descriptors,
		after.Descriptors-before.Descriptors,
	)

	t.Logf(
		"goroutines: before=%d after=%d delta=%d",
		before.Goroutines,
		after.Goroutines,
		after.Goroutines-before.Goroutines,
	)

	t.Logf(
		"heap allocation: before=%d after=%d delta=%d bytes",
		before.HeapAlloc,
		after.HeapAlloc,
		int64(after.HeapAlloc)-int64(before.HeapAlloc),
	)

	t.Logf(
		"heap objects: before=%d after=%d delta=%d",
		before.HeapObjects,
		after.HeapObjects,
		int64(after.HeapObjects)-int64(before.HeapObjects),
	)

	if after.Descriptors > before.Descriptors+2 {
		t.Errorf(
			"possible descriptor leak: before=%d after=%d",
			before.Descriptors,
			after.Descriptors,
		)
	}

	if !settled || after.Goroutines > before.Goroutines {
		if profile := pprof.Lookup("goroutine"); profile != nil {
			_ = profile.WriteTo(os.Stderr, 2)
		}

		t.Errorf(
			"possible goroutine leak: before=%d after=%d",
			before.Goroutines,
			after.Goroutines,
		)
	}
}
