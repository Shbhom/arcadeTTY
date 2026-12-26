package terminal

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func setTestTerminalSize(
	t *testing.T,
	file *os.File,
	rows, cols uint16,
) {
	t.Helper()

	if err := pty.Setsize(file, &pty.Winsize{
		Rows: rows,
		Cols: cols,
	}); err != nil {
		t.Fatalf("set terminal size: %v", err)
	}
}

func waitForTerminalSize(
	t *testing.T,
	file *os.File,
	rows, cols uint16,
) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)

	for {
		size, err := pty.GetsizeFull(file)
		if err != nil {
			t.Fatalf("read terminal size: %v", err)
		}

		if size.Rows == rows && size.Cols == cols {
			return
		}

		if time.Now().After(deadline) {
			t.Fatalf(
				"resize timed out: expected %dx%d, got %dx%d",
				rows,
				cols,
				size.Rows,
				size.Cols,
			)
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func TestBridgeAutomaticResize(t *testing.T) {
	master, slave := openTestPTY(t)

	setTestTerminalSize(t, master, 40, 120)

	p := startTestProcess(t, "sleep 60")

	bridge, err := NewBridge(slave, p)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	done := make(chan struct{})
	var runErr error

	go func() {
		defer close(done)
		runErr = bridge.Run(ctx)
	}()

	t.Cleanup(func() {
		cancel()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("bridge did not stop during cleanup")
		}
	})

	t.Run("initial synchronization", func(t *testing.T) {
		waitForTerminalSize(t, p.PTY(), 40, 120)
	})

	t.Run("automatic resize", func(t *testing.T) {
		setTestTerminalSize(t, master, 50, 160)
		waitForTerminalSize(t, p.PTY(), 50, 160)
	})

	t.Run("repeated resizing", func(t *testing.T) {
		sizes := []pty.Winsize{
			{Rows: 24, Cols: 80},
			{Rows: 60, Cols: 200},
			{Rows: 15, Cols: 50},
			{Rows: 35, Cols: 100},
		}

		for _, size := range sizes {
			setTestTerminalSize(
				t, master, size.Rows, size.Cols,
			)

			waitForTerminalSize(
				t, p.PTY(), size.Rows, size.Cols,
			)
		}
	})

	t.Run("rapid resizing", func(t *testing.T) {
		for i := uint16(0); i < 50; i++ {
			setTestTerminalSize(
				t, master, 30+i, 100+i,
			)
		}

		waitForTerminalSize(t, p.PTY(), 79, 149)
	})

	t.Run("zero dimensions", func(t *testing.T) {
		setTestTerminalSize(t, master, 0, 0)

		// Allow multiple resize checks to occur.
		deadline := time.Now().Add(3 * resizeInterval)

		for time.Now().Before(deadline) {
			size, err := pty.GetsizeFull(p.PTY())
			if err != nil {
				t.Fatal(err)
			}

			if size.Rows != 79 || size.Cols != 149 {
				t.Fatalf(
					"invalid dimensions propagated: %dx%d",
					size.Rows,
					size.Cols,
				)
			}

			time.Sleep(10 * time.Millisecond)
		}
	})

	t.Run("recovery after zero dimensions", func(t *testing.T) {
		setTestTerminalSize(t, master, 45, 150)
		waitForTerminalSize(t, p.PTY(), 45, 150)
	})

	t.Run("cancellation during resize", func(t *testing.T) {
		setTestTerminalSize(t, master, 55, 180)

		cancel()

		select {
		case <-done:
			if !errors.Is(runErr, context.Canceled) {
				t.Fatalf(
					"unexpected bridge error: %v",
					runErr,
				)
			}

		case <-time.After(2 * time.Second):
			t.Fatal("bridge did not respond to cancellation")
		}
	})
}

func TestSyncGameSizeDeduplication(t *testing.T) {
	sessionMaster, sessionSlave := openTestPTY(t)
	gameMaster, gameSlave := openTestPTY(t)

	sessionFD := int(sessionSlave.Fd())
	gameFD := int(gameSlave.Fd())

	var lastSize unix.Winsize

	// Initial synchronization.
	setTestTerminalSize(t, sessionMaster, 40, 120)

	if err := syncGameSize(
		sessionFD, gameFD, &lastSize,
	); err != nil {
		t.Fatal(err)
	}

	waitForTerminalSize(t, gameMaster, 40, 120)

	// Independently change the game dimensions.
	setTestTerminalSize(t, gameMaster, 25, 80)

	// Session dimensions have not changed.
	if err := syncGameSize(
		sessionFD, gameFD, &lastSize,
	); err != nil {
		t.Fatal(err)
	}

	size, err := pty.GetsizeFull(gameMaster)
	if err != nil {
		t.Fatal(err)
	}

	if size.Rows != 25 || size.Cols != 80 {
		t.Fatal("unchanged session dimensions triggered a resize")
	}

	// Changing session dimensions should resume synchronization.
	setTestTerminalSize(t, sessionMaster, 50, 160)

	if err := syncGameSize(
		sessionFD, gameFD, &lastSize,
	); err != nil {
		t.Fatal(err)
	}

	waitForTerminalSize(t, gameMaster, 50, 160)

	if lastSize.Row != 50 || lastSize.Col != 160 {
		t.Fatal("cached dimensions were not updated")
	}
}
