package sandbox

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	BubblewrapPath = "/usr/bin/bwrap"

	GamePath      = "/game"
	WorkspacePath = "/workspace"
	ContextPath   = "/workspace/context.json"
	ScorePath     = "/workspace/score.txt"
	TempPath      = "/tmp"
)

var validTerminalType = regexp.MustCompile(
	`^[a-zA-Z0-9][a-zA-Z0-9._+-]{0,63}$`,
)

// Config describes a game and its execution-owned workspace.
type Config struct {
	Binary       string
	WorkspaceDir string
	Terminal     string
}

// Command describes a prepared but unstarted sandbox command.
type Command struct {
	Binary     string
	Args       []string
	Env        []string
	WorkingDir string
}

// BuildLinuxCommand constructs a Bubblewrap command.
//
// The caller must supply an already validated, trusted
// game executable and an execution-owned workspace.
//
// This function does not execute any processes or
// allocate operating-system resources.
func BuildLinuxCommand(cfg Config) (Command, error) {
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

	contextFile := filepath.Join(
		cfg.WorkspaceDir,
		"context.json",
	)

	args := []string{
		// Namespace isolation.
		"--unshare-user",
		"--unshare-pid",
		"--unshare-net",
		"--unshare-ipc",
		"--unshare-uts",
		"--unshare-cgroup",

		// Privilege and lifecycle restrictions.
		"--disable-userns",
		"--die-with-parent",
		"--new-session",
		"--cap-drop", "ALL",
		"--hostname", "arcade-game",

		// Prevent environment inheritance.
		"--clearenv",

		// Individual game executable.
		"--ro-bind", cfg.Binary, GamePath,

		// Execution-owned workspace.
		"--bind", cfg.WorkspaceDir, WorkspacePath,

		// Prevent modification of game context.
		"--ro-bind", contextFile, ContextPath,

		// Isolated process and device filesystems.
		"--proc", "/proc",
		"--remount-ro", "/proc",
		"--dev", "/dev",

		// Private temporary storage.
		"--tmpfs", TempPath,

		// Protect the sandbox root filesystem.
		"--remount-ro", "/",

		// Sandbox working directory.
		"--chdir", WorkspacePath,

		// Explicit game environment.
		"--setenv", "HOME", WorkspacePath,
		"--setenv", "TMPDIR", TempPath,
		"--setenv", "TERM", term,
		"--setenv", "COLORTERM", "truecolor",
		"--setenv", "LANG", "C.UTF-8",

		// Game communication paths.
		"--setenv", "ARCADE_CONTEXT_FILE", ContextPath,
		"--setenv", "ARCADE_SCORE_FILE", ScorePath,

		// Execute only the selected game.
		"--", GamePath,
	}

	return Command{
		Binary: BubblewrapPath,
		Args:   args,

		// An explicitly empty environment is
		// different from a nil environment.
		Env: []string{},

		WorkingDir: "/",
	}, nil
}

func validatePath(path string) error {
	if path == "" {
		return fmt.Errorf("path is required")
	}

	if strings.ContainsRune(path, 0) {
		return fmt.Errorf("path contains a null byte")
	}

	if !filepath.IsAbs(path) {
		return fmt.Errorf("absolute path is required")
	}

	if filepath.Clean(path) != path {
		return fmt.Errorf("path must be normalized")
	}

	if path == "/" {
		return fmt.Errorf("root path is not allowed")
	}

	return nil
}
