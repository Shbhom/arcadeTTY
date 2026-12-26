package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/shubhom/arcadeTTY/internal/process"
	"golang.org/x/sys/unix"
)

const (
	bridgeBufferSize = 32 * 1024
	pollTimeout      = 25 // milliseconds
	drainTimeout     = 500 * time.Millisecond
	resizeInterval   = 100 * time.Millisecond
)

type Bridge struct {
	session *os.File
	process *process.Process
}

func NewBridge(
	session *os.File,
	p *process.Process,
) (*Bridge, error) {
	if session == nil {
		return nil, errors.New("session terminal is required")
	}

	if p == nil || p.PTY() == nil {
		return nil, errors.New("managed process is required")
	}

	return &Bridge{
		session: session,
		process: p,
	}, nil
}

func enableNonBlocking(fd int) (func() error, error) {
	flags, err := unix.FcntlInt(
		uintptr(fd),
		unix.F_GETFL,
		0,
	)
	if err != nil {
		return nil, err
	}

	_, err = unix.FcntlInt(
		uintptr(fd),
		unix.F_SETFL,
		flags|unix.O_NONBLOCK,
	)
	if err != nil {
		return nil, err
	}

	return func() error {
		_, err := unix.FcntlInt(
			uintptr(fd),
			unix.F_SETFL,
			flags,
		)

		return err
	}, nil
}

func retryable(err error) bool {
	return errors.Is(err, unix.EAGAIN) ||
		errors.Is(err, unix.EWOULDBLOCK) ||
		errors.Is(err, unix.EINTR)
}

func (b *Bridge) Run(ctx context.Context) (runErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}

	// Acquire an independently owned session descriptor.
	session, err := DuplicateDescriptor(b.session)
	if err != nil {
		return fmt.Errorf("duplicate session terminal: %w", err)
	}

	defer func() {
		runErr = errors.Join(runErr, session.Close())
	}()

	// Acquire an independently owned game descriptor.
	game, err := DuplicateDescriptor(b.process.PTY())
	if err != nil {
		return fmt.Errorf("duplicate game terminal: %w", err)
	}

	defer func() {
		runErr = errors.Join(runErr, game.Close())
	}()

	sessionFD := session.FD()
	gameFD := game.FD()

	// Preserve and restore the session terminal mode.
	oldState, err := term.MakeRaw(uintptr(sessionFD))
	if err != nil {
		return fmt.Errorf("enable raw terminal mode: %w", err)
	}

	defer func() {
		runErr = errors.Join(
			runErr,
			term.Restore(uintptr(sessionFD), oldState),
		)
	}()

	// Enable non-blocking session I/O.
	restoreSession, err := enableNonBlocking(sessionFD)
	if err != nil {
		return fmt.Errorf("configure session terminal: %w", err)
	}

	defer func() {
		runErr = errors.Join(runErr, restoreSession())
	}()

	// Enable non-blocking game I/O.
	restoreGame, err := enableNonBlocking(gameFD)
	if err != nil {
		return fmt.Errorf("configure game terminal: %w", err)
	}

	defer func() {
		runErr = errors.Join(runErr, restoreGame())
	}()

	return b.forward(ctx, sessionFD, gameFD)
}

func (b *Bridge) forward(
	ctx context.Context,
	sessionFD int,
	gameFD int,
) error {
	input := make([]byte, 0, bridgeBufferSize)
	output := make([]byte, 0, bridgeBufferSize)

	scratch := make([]byte, bridgeBufferSize)

	var exited, gameEOF, gameHungUp bool
	var drainDeadline time.Time

	var lastSize unix.Winsize
	var nextResizeCheck time.Time

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		if !exited {
			select {
			case <-b.process.Done():
				exited = true
				input = input[:0]
			default:
			}
		}

		if !exited && !gameEOF && !gameHungUp {
			now := time.Now()

			if !now.Before(nextResizeCheck) {
				nextResizeCheck = now.Add(resizeInterval)

				_ = syncGameSize(
					sessionFD,
					gameFD,
					&lastSize,
				)
			}
		}

		if exited || gameEOF || gameHungUp {
			if drainDeadline.IsZero() {
				drainDeadline = time.Now().Add(drainTimeout)
			}

			if exited && gameEOF && len(output) == 0 {
				return nil
			}

			if time.Now().After(drainDeadline) {
				if !exited && gameEOF {
					return errors.New(
						"game terminal closed before process exited",
					)
				}

				return errors.New("game output drain timed out")
			}
		}

		fds := []unix.PollFd{
			{Fd: int32(sessionFD)},
			{Fd: int32(gameFD)},
		}

		// Read session input only when the game can
		// still receive it and buffer capacity exists.
		if !exited && !gameEOF && !gameHungUp &&
			len(input) < bridgeBufferSize {
			fds[0].Events |= unix.POLLIN
		}

		if len(output) > 0 {
			fds[0].Events |= unix.POLLOUT
		}

		if !gameEOF && len(output) < bridgeBufferSize {
			fds[1].Events |= unix.POLLIN
		}

		if !exited && !gameEOF && !gameHungUp &&
			len(input) > 0 {
			fds[1].Events |= unix.POLLOUT
		}

		// Temporarily exclude descriptors for which
		// we have no useful I/O operations to perform.
		for i := range fds {
			if fds[i].Events == 0 {
				fds[i].Fd = -1
			}
		}

		_, err := unix.Poll(fds, pollTimeout)
		if err != nil {
			if retryable(err) {
				continue
			}

			return fmt.Errorf("terminal poll: %w", err)
		}

		sessionEvents := fds[0].Revents
		gameEvents := fds[1].Revents

		if gameEvents&unix.POLLNVAL != 0 {
			return errors.New("invalid game terminal descriptor")
		}

		if gameEvents&(unix.POLLHUP|unix.POLLERR) != 0 {
			gameHungUp = true
			input = input[:0]
		}

		if sessionEvents&(unix.POLLHUP|
			unix.POLLERR|
			unix.POLLNVAL) != 0 {
			return io.EOF
		}

		// Player -> input buffer.
		if sessionEvents&unix.POLLIN != 0 &&
			!exited && !gameEOF && !gameHungUp &&
			len(input) < bridgeBufferSize {
			available := bridgeBufferSize - len(input)

			n, err := unix.Read(
				sessionFD,
				scratch[:available],
			)

			if n > 0 {
				input = append(input, scratch[:n]...)
			}

			if err != nil && !retryable(err) {
				return fmt.Errorf("read session: %w", err)
			}

			if n == 0 && err == nil {
				return io.EOF
			}
		}

		// Input buffer -> game.
		if gameEvents&unix.POLLOUT != 0 &&
			len(input) > 0 &&
			!exited && !gameEOF && !gameHungUp {

			n, err := unix.Write(gameFD, input)

			if n > 0 {
				input = consume(input, n)
			}

			if errors.Is(err, unix.EIO) {
				gameHungUp = true
				input = input[:0]
			} else if err != nil && !retryable(err) {
				return fmt.Errorf("write game: %w", err)
			}
		}

		// Game -> output buffer.
		if gameEvents&(unix.POLLIN|
			unix.POLLHUP|
			unix.POLLERR) != 0 && !gameEOF {
			available := bridgeBufferSize - len(output)

			if available > 0 {
				n, err := unix.Read(
					gameFD,
					scratch[:available],
				)

				if n > 0 {
					output = append(output, scratch[:n]...)
				}

				switch {
				case errors.Is(err, unix.EIO):
					gameEOF = true

				case n == 0 && err == nil:
					gameEOF = true

				case n <= 0 &&
					gameEvents&unix.POLLHUP != 0 &&
					(errors.Is(err, unix.EAGAIN) ||
						errors.Is(err, unix.EWOULDBLOCK)):
					gameEOF = true

				case n <= 0 &&
					gameEvents&unix.POLLERR != 0 &&
					(errors.Is(err, unix.EAGAIN) ||
						errors.Is(err, unix.EWOULDBLOCK)):
					return errors.New(
						"game terminal reported an I/O error without readable data",
					)

				case err != nil && !retryable(err):
					return fmt.Errorf("read game: %w", err)
				}
			}
		}

		// Discard pending input when the game
		// can no longer receive it.
		if gameEOF {
			input = input[:0]
		}

		// Output buffer -> player.
		if sessionEvents&unix.POLLOUT != 0 &&
			len(output) > 0 {
			n, err := unix.Write(sessionFD, output)

			if n > 0 {
				output = consume(output, n)
			}

			if err != nil && !retryable(err) {
				return fmt.Errorf("write session: %w", err)
			}
		}
	}
}

func consume(buffer []byte, n int) []byte {
	copy(buffer, buffer[n:])

	return buffer[:len(buffer)-n]
}

func (b *Bridge) SyncSize() (syncErr error) {
	session, err := DuplicateDescriptor(b.session)
	if err != nil {
		return fmt.Errorf("duplicate session terminal: %w", err)
	}

	defer func() {
		syncErr = errors.Join(syncErr, session.Close())
	}()

	size, err := unix.IoctlGetWinsize(
		session.FD(),
		unix.TIOCGWINSZ,
	)
	if err != nil {
		return fmt.Errorf("read session size: %w", err)
	}

	if size.Row == 0 || size.Col == 0 {
		return nil
	}

	return b.process.Resize(size.Row, size.Col)
}

func readBridgeBytes(
	t *testing.T,
	master *os.File,
	expected int,
	timeout time.Duration,
) []byte {
	t.Helper()

	descriptor, err := DuplicateDescriptor(master)
	if err != nil {
		t.Fatal(err)
	}
	defer descriptor.Close()

	fd := descriptor.FD()

	restore, err := enableNonBlocking(fd)
	if err != nil {
		t.Fatal(err)
	}
	defer restore()

	deadline := time.Now().Add(timeout)

	received := make([]byte, 0, expected)
	buffer := make([]byte, 8192)

	for len(received) < expected {
		if time.Now().After(deadline) {
			t.Fatalf(
				"output read timed out: received=%d expected=%d",
				len(received),
				expected,
			)
		}

		fds := []unix.PollFd{
			{
				Fd:     int32(fd),
				Events: unix.POLLIN,
			},
		}

		_, err := unix.Poll(fds, pollTimeout)
		if err != nil {
			if retryable(err) {
				continue
			}
			t.Fatal(err)
		}

		if fds[0].Revents&unix.POLLIN == 0 {
			if fds[0].Revents&(unix.POLLHUP|
				unix.POLLERR|
				unix.POLLNVAL) != 0 {
				t.Fatal("terminal closed before output completed")
			}

			continue
		}

		remaining := expected - len(received)
		readSize := min(remaining, len(buffer))

		n, err := unix.Read(fd, buffer[:readSize])

		if n > 0 {
			received = append(received, buffer[:n]...)
		}

		if err != nil && !retryable(err) {
			t.Fatal(err)
		}

		if n == 0 && err == nil {
			t.Fatal("unexpected terminal EOF")
		}
	}

	return received
}

func syncGameSize(
	sessionFD, gameFD int,
	lastSize *unix.Winsize,
) error {
	size, err := unix.IoctlGetWinsize(
		sessionFD,
		unix.TIOCGWINSZ,
	)
	if err != nil {
		return err
	}

	if size.Row == 0 || size.Col == 0 {
		return nil
	}

	if size.Row == lastSize.Row &&
		size.Col == lastSize.Col {
		return nil
	}

	if err := unix.IoctlSetWinsize(
		gameFD,
		unix.TIOCSWINSZ,
		size,
	); err != nil {
		return err
	}

	*lastSize = *size

	return nil
}
