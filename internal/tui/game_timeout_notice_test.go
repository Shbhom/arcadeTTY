package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/shubhom/arcadeTTY/internal/lifecycle"
)

func TestGameTimeoutNotice(t *testing.T) {
	// No store is provided: timeout must never attempt score submission.
	m := &menuModel{gameRunning: true}

	model, _ := m.Update(GameFinishedMsg{
		GameSlug: "dino",
		Score:    12345,
		Err:      errors.Join(lifecycle.ErrGameExecutionTimeout, context.DeadlineExceeded),
	})
	if model != m || m.gameRunning {
		t.Fatal("timed-out game did not return to menu")
	}
	if !strings.Contains(m.notice, "Game time limit reached") {
		t.Fatalf("unexpected notice: %q", m.notice)
	}
}
