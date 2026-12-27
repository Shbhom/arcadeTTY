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

	return Command{
		Binary:     cfg.Binary,
		WorkingDir: cfg.WorkspaceDir,
		Env: BuildDevelopmentEnvironment(
			cfg.Terminal,
			cfg.WorkspaceDir,
		),
	}, nil
}

// BuildDevelopmentEnvironment constructs the restricted
// environment for direct development game execution.
func BuildDevelopmentEnvironment(
	term string,
	workspaceDir string,
) []string {
	if !validTerminalType.MatchString(term) {
		term = "xterm-256color"
	}

	return []string{
		"TERM=" + term,
		"COLORTERM=truecolor",
		"LANG=C.UTF-8",
		"HOME=" + workspaceDir,
		"TMPDIR=" + workspaceDir,

		"ARCADE_SCORE_FILE=" + filepath.Join(
			workspaceDir,
			"score.txt",
		),

		"ARCADE_CONTEXT_FILE=" + filepath.Join(
			workspaceDir,
			"context.json",
		),
	}
}
