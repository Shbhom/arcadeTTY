package process

import (
	"fmt"
	"os"
	"os/exec"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// startPTY starts a process inside a pseudo-terminal.
func startPTY(
	cmd *exec.Cmd,
	rows, cols uint16,
) (*os.File, error) {
	if rows == 0 {
		rows = 24
	}

	if cols == 0 {
		cols = 80
	}

	size := &pty.Winsize{
		Rows: rows,
		Cols: cols,
	}

	master, err := pty.StartWithSize(cmd, size)
	if err != nil {
		return nil, fmt.Errorf(
			"start process with PTY: %w", err,
		)
	}

	return master, nil
}

// resizePTY updates the dimensions of a running PTY
// while protecting the descriptor against concurrent closure.
func resizePTY(
	master *os.File,
	rows, cols uint16,
) error {
	if master == nil {
		return fmt.Errorf("PTY is not initialized")
	}

	if rows == 0 || cols == 0 {
		return fmt.Errorf("invalid terminal dimensions")
	}

	raw, err := master.SyscallConn()
	if err != nil {
		return fmt.Errorf("access PTY: %w", err)
	}

	var resizeErr error

	err = raw.Control(func(fd uintptr) {
		resizeErr = unix.IoctlSetWinsize(
			int(fd),
			unix.TIOCSWINSZ,
			&unix.Winsize{
				Row: rows,
				Col: cols,
			},
		)
	})

	if err != nil {
		return fmt.Errorf("access PTY descriptor: %w", err)
	}

	if resizeErr != nil {
		return fmt.Errorf("resize PTY: %w", resizeErr)
	}

	return nil
}
