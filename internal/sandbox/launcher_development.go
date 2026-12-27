package sandbox

import (
	"fmt"
	"path/filepath"
)

type developmentLauncher struct{}

var _ Launcher = (*developmentLauncher)(nil)

func NewDevelopmentLauncher() Launcher {
	return &developmentLauncher{}
}

func (l *developmentLauncher) Build(
	cfg Config,
) (Command, error) {
	if err := validatePath(cfg.Binary); err != nil {
		return Command{}, fmt.Errorf(
			"invalid game binary: %w",
			err,
		)
	}

	if err := validatePath(cfg.WorkspaceDir); err != nil {
		return Command{}, fmt.Errorf(
			"invalid game workspace: %w",
			err,
		)
	}

	term := cfg.Terminal

	if !validTerminalType.MatchString(term) {
		term = "xterm-256color"
	}

	return Command{
		Binary: cfg.Binary,

		WorkingDir: cfg.WorkspaceDir,

		Env: []string{
			"TERM=" + term,
			"COLORTERM=truecolor",
			"LANG=C.UTF-8",
			"HOME=" + cfg.WorkspaceDir,
			"TMPDIR=" + cfg.WorkspaceDir,

			"ARCADE_SCORE_FILE=" + filepath.Join(
				cfg.WorkspaceDir,
				"score.txt",
			),

			"ARCADE_CONTEXT_FILE=" + filepath.Join(
				cfg.WorkspaceDir,
				"context.json",
			),
		},
	}, nil
}
