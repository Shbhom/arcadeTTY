package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

type Workspace struct {
	path string

	closeOnce sync.Once
	closeErr  error
}

func New() (*Workspace, error) {
	path, err := os.MkdirTemp("", "arcade-game-*")
	if err != nil {
		return nil, fmt.Errorf("create game workspace: %w", err)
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
	data, err := os.ReadFile(w.ScorePath())
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("read game score: %w", err)
	}

	score, err := strconv.Atoi(
		strings.TrimSpace(string(data)),
	)
	if err != nil {
		return 0, fmt.Errorf("parse game score: %w", err)
	}

	if score < 0 {
		return 0, errors.New("game score cannot be negative")
	}

	return score, nil
}

func (w *Workspace) Close() error {
	w.closeOnce.Do(func() {
		w.closeErr = os.RemoveAll(w.path)
	})

	return w.closeErr
}
