package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

const maxScoreFileSize = 64

type Workspace struct {
	path string

	closeOnce sync.Once
	closeErr  error
}

func New() (*Workspace, error) {
	root, err := storageRoot()
	if err != nil {
		return nil, err
	}

	path, err := os.MkdirTemp(root, "arcade-game-*")
	if err != nil {
		return nil, fmt.Errorf(
			"create game workspace: %w",
			err,
		)
	}

	return &Workspace{
		path: path,
	}, nil
}

func (w *Workspace) Path() string {
	return w.path
}

func (w *Workspace) ContextPath() string {
	return filepath.Join(w.path, "context.json")
}

func (w *Workspace) ScorePath() string {
	return filepath.Join(w.path, "score.txt")
}

func (w *Workspace) WriteContext(data any) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode game context: %w", err)
	}

	if err := os.WriteFile(
		w.ContextPath(),
		encoded,
		0o600,
	); err != nil {
		return fmt.Errorf("write game context: %w", err)
	}

	return nil
}

func (w *Workspace) ReadScore() (int, error) {
	fd, err := unix.Open(
		w.ScorePath(),
		unix.O_RDONLY|
			unix.O_NOFOLLOW|
			unix.O_NONBLOCK|
			unix.O_CLOEXEC,
		0,
	)
	if errors.Is(err, unix.ENOENT) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("open game score: %w", err)
	}

	file := os.NewFile(uintptr(fd), w.ScorePath())
	if file == nil {
		_ = unix.Close(fd)
		return 0, errors.New("invalid score file descriptor")
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return 0, fmt.Errorf("inspect game score: %w", err)
	}

	if !info.Mode().IsRegular() {
		return 0, errors.New(
			"game score must be a regular file",
		)
	}

	if info.Size() > maxScoreFileSize {
		return 0, errors.New(
			"game score file exceeds maximum size",
		)
	}

	data, err := io.ReadAll(
		io.LimitReader(file, maxScoreFileSize+1),
	)
	if err != nil {
		return 0, fmt.Errorf("read game score: %w", err)
	}

	if len(data) > maxScoreFileSize {
		return 0, errors.New(
			"game score file exceeds maximum size",
		)
	}

	score, err := strconv.Atoi(
		strings.TrimSpace(string(data)),
	)
	if err != nil {
		return 0, fmt.Errorf("parse game score: %w", err)
	}

	if score < 0 {
		return 0, errors.New(
			"game score cannot be negative",
		)
	}

	return score, nil
}

func (w *Workspace) Close() error {
	w.closeOnce.Do(func() {
		w.closeErr = os.RemoveAll(w.path)
	})

	return w.closeErr
}
