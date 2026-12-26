package main

import (
	"regexp"

	"github.com/shubhom/arcadeTTY/internal/workspace"
)

var validTerminalType = regexp.MustCompile(
	`^[a-zA-Z0-9][a-zA-Z0-9._+-]{0,63}$`,
)

func buildGameEnvironment(
	term string,
	w *workspace.Workspace,
) []string {
	if !validTerminalType.MatchString(term) {
		term = "xterm-256color"
	}

	return []string{
		"TERM=" + term,
		"COLORTERM=truecolor",
		"LANG=C.UTF-8",
		"HOME=" + w.Path(),
		"TMPDIR=" + w.Path(),
		"ARCADE_SCORE_FILE=" + w.ScorePath(),
		"ARCADE_CONTEXT_FILE=" + w.ContextPath(),
	}
}
