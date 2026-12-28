package tui

import (
	"strings"
	"testing"

	"github.com/shubhom/arcadeTTY/internal/gamestart"
)

func TestGameStartTimeoutNotice(t *testing.T) {
	// No store: expiry must never attempt score submission.
	m := &menuModel{gameRunning: true}

	model, _ := m.Update(GameFinishedMsg{
		GameSlug: "dino",
		Score:    12345,
		Err:      gamestart.ErrStartTimeout,
	})
	if model != m || m.gameRunning {
		t.Fatal("expired start screen did not return to menu")
	}
	if !strings.Contains(m.notice, "Game did not start in time") {
		t.Fatalf("unexpected notice: %q", m.notice)
	}
}
