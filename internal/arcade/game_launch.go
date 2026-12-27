package arcade

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/shubhom/arcadeTTY/internal/process"
	"github.com/shubhom/arcadeTTY/internal/sandbox"
	"github.com/shubhom/arcadeTTY/internal/workspace"
)

func newGameSandboxLauncher(
	newLauncher func() (sandbox.Launcher, error),
) (sandbox.Launcher, error) {
	launcher, err := newLauncher()
	if err != nil {
		return nil, fmt.Errorf(
			"initialize game sandbox: %w",
			err,
		)
	}

	if launcher == nil {
		return nil, fmt.Errorf(
			"game sandbox launcher is unavailable",
		)
	}

	return launcher, nil
}

func prepareGameProcessConfig(
	launcher sandbox.Launcher,
	id string,
	binary string,
	term string,
	w *workspace.Workspace,
	rows, cols uint16,
) (process.Config, error) {
	if launcher == nil {
		return process.Config{}, fmt.Errorf(
			"game sandbox launcher is not initialized",
		)
	}

	if w == nil {
		return process.Config{}, fmt.Errorf(
			"game workspace is required",
		)
	}

	cmd, err := launcher.Build(sandbox.Config{
		Binary:       binary,
		WorkspaceDir: w.Path(),
		Terminal:     term,
	})
	if err != nil {
		return process.Config{}, fmt.Errorf(
			"prepare game execution command: %w",
			err,
		)
	}

	if !filepath.IsAbs(cmd.Binary) {
		return process.Config{}, fmt.Errorf(
			"invalid game execution binary",
		)
	}

	if !filepath.IsAbs(cmd.WorkingDir) {
		return process.Config{}, fmt.Errorf(
			"invalid game execution working directory",
		)
	}

	// A nil environment causes os/exec to inherit
	// the server's environment.
	if cmd.Env == nil {
		return process.Config{}, fmt.Errorf(
			"game execution environment must not be nil",
		)
	}

	return process.Config{
		ID:          id,
		Binary:      cmd.Binary,
		Args:        cmd.Args,
		Env:         cmd.Env,
		WorkingDir:  cmd.WorkingDir,
		Rows:        rows,
		Cols:        cols,
		GracePeriod: 3 * time.Second,
	}, nil
}
