package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/creack/pty"
	"github.com/shubhom/arcadeTTY/internal/process"
	"golang.org/x/sys/unix"
)

const (
	bridgeBufferSize = 32 * 1024
	pollTimeout      = 25 // milliseconds
	drainTimeout     = 500 * time.Millisecond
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
	sessionFD := int(b.session.Fd())
	gameFD := int(b.process.PTY().Fd())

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

	restoreSession, err := enableNonBlocking(sessionFD)
	if err != nil {
		return fmt.Errorf("configure session terminal: %w", err)
	}

	defer func() {
		runErr = errors.Join(runErr, restoreSession())
	}()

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

	var exited bool
	var gameEOF bool
	var drainDeadline time.Time

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		if !exited {
			select {
			case <-b.process.Done():
				exited = true
				input = input[:0]
				drainDeadline = time.Now().Add(drainTimeout)
			default:
			}
		}

		if exited {
			if gameEOF && len(output) == 0 {
				return nil
			}

			if time.Now().After(drainDeadline) {
				return errors.New("game output drain timed out")
			}
		}

		fds := []unix.PollFd{
			{Fd: int32(sessionFD)},
			{Fd: int32(gameFD)},
		}

		// Read player input only while the game is running.
		if !exited && !gameEOF && len(input) < bridgeBufferSize {
			fds[0].Events |= unix.POLLIN
		}

		// Forward buffered game output.
		if len(output) > 0 {
			fds[0].Events |= unix.POLLOUT
		}

		// Read game output, including final output after exit.
		if !gameEOF && len(output) < bridgeBufferSize {
			fds[1].Events |= unix.POLLIN
		}

		// Forward buffered player input.
		if !exited && !gameEOF && len(input) > 0 {
			fds[1].Events |= unix.POLLOUT
		}

		if gameEOF {
			fds[1].Fd = -1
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

		if sessionEvents&(unix.POLLHUP|
			unix.POLLERR|
			unix.POLLNVAL) != 0 {
			return io.EOF
		}

		// Player -> input buffer.
		if sessionEvents&unix.POLLIN != 0 && !exited {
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
			len(input) > 0 && !exited {
			n, err := unix.Write(gameFD, input)

			if n > 0 {
				input = consume(input, n)
			}

			if errors.Is(err, unix.EIO) {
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

				case err != nil && !retryable(err):
					return fmt.Errorf("read game: %w", err)
				}
			}
		}

		if gameEvents&unix.POLLNVAL != 0 {
			return errors.New("invalid game terminal descriptor")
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

func (b *Bridge) SyncSize() error {
	size, err := pty.GetsizeFull(b.session)
	if err != nil {
		return fmt.Errorf("read session size: %w", err)
	}

	if size.Rows == 0 || size.Cols == 0 {
		return nil
	}

	return b.process.Resize(size.Rows, size.Cols)
}
