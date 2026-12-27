package sandbox

import (
	"reflect"
	"testing"
)

func TestDevelopmentLauncherBuild(t *testing.T) {
	t.Setenv("PRIVATE_SERVER_SECRET", "must-not-be-inherited")

	launcher := NewDevelopmentLauncher()

	cfg := Config{
		Binary:       "/opt/arcadetty/games/dino",
		WorkspaceDir: "/tmp/arcade-game-123",
		Terminal:     "xterm-256color",
	}

	cmd, err := launcher.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}

	if cmd.Binary != cfg.Binary {
		t.Fatalf("unexpected binary: %q", cmd.Binary)
	}

	if len(cmd.Args) != 0 {
		t.Fatal("development launcher returned unexpected arguments")
	}

	if cmd.WorkingDir != cfg.WorkspaceDir {
		t.Fatalf(
			"unexpected working directory: %q",
			cmd.WorkingDir,
		)
	}

	expectedEnv := []string{
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"LANG=C.UTF-8",
		"HOME=/tmp/arcade-game-123",
		"TMPDIR=/tmp/arcade-game-123",
		"ARCADE_SCORE_FILE=/tmp/arcade-game-123/score.txt",
		"ARCADE_CONTEXT_FILE=/tmp/arcade-game-123/context.json",
	}

	if !reflect.DeepEqual(cmd.Env, expectedEnv) {
		t.Fatalf(
			"unexpected development environment:\ngot: %q\nwant: %q",
			cmd.Env,
			expectedEnv,
		)
	}
}

func TestDevelopmentLauncherInvalidPaths(t *testing.T) {
	launcher := NewDevelopmentLauncher()

	tests := []Config{
		{
			Binary:       "",
			WorkspaceDir: "/tmp/arcade-game-123",
		},
		{
			Binary:       "bin/dino",
			WorkspaceDir: "/tmp/arcade-game-123",
		},
		{
			Binary:       "/opt/arcadetty/games/dino",
			WorkspaceDir: "",
		},
		{
			Binary:       "/opt/arcadetty/games/dino",
			WorkspaceDir: "/",
		},
	}

	for _, cfg := range tests {
		if _, err := launcher.Build(cfg); err == nil {
			t.Fatalf("invalid configuration accepted: %+v", cfg)
		}
	}
}

func TestDevelopmentLauncherTerminalFallback(t *testing.T) {
	launcher := NewDevelopmentLauncher()

	cmd, err := launcher.Build(Config{
		Binary:       "/opt/arcadetty/games/dino",
		WorkspaceDir: "/tmp/arcade-game-123",
		Terminal:     "--invalid-terminal",
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, value := range cmd.Env {
		if value == "TERM=xterm-256color" {
			return
		}
	}

	t.Fatal("safe terminal fallback missing")
}
