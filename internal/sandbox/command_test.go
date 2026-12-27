package sandbox

import (
	"reflect"
	"strings"
	"testing"
)

func TestBuildLinuxCommand(t *testing.T) {
	cfg := Config{
		Binary:       "/opt/arcadetty/games/dino",
		WorkspaceDir: "/tmp/arcade-game-123",
		Terminal:     "xterm-256color",
	}

	cmd, err := BuildLinuxCommand(cfg)
	if err != nil {
		t.Fatal(err)
	}

	if cmd.Binary != "/usr/bin/bwrap" {
		t.Fatalf("unexpected binary: %q", cmd.Binary)
	}

	if cmd.WorkingDir != "/" {
		t.Fatalf(
			"unexpected host working directory: %q",
			cmd.WorkingDir,
		)
	}

	// A nil environment would inherit the
	// entire parent process environment.
	if cmd.Env == nil {
		t.Fatal("sandbox environment must not be nil")
	}

	if len(cmd.Env) != 0 {
		t.Fatal("sandbox launcher inherited environment variables")
	}

	expectedArgs := []string{
		"--unshare-user",
		"--unshare-pid",
		"--unshare-net",
		"--unshare-ipc",
		"--unshare-uts",
		"--unshare-cgroup",

		"--disable-userns",
		"--die-with-parent",
		"--new-session",
		"--cap-drop", "ALL",
		"--hostname", "arcade-game",

		"--clearenv",

		"--ro-bind", "/opt/arcadetty/games/dino", "/game",

		"--bind", "/tmp/arcade-game-123", "/workspace",

		"--ro-bind",
		"/tmp/arcade-game-123/context.json",
		"/workspace/context.json",

		"--proc", "/proc",
		"--remount-ro", "/proc",
		"--dev", "/dev",

		"--tmpfs", "/tmp",
		"--remount-ro", "/",

		"--chdir", "/workspace",

		"--setenv", "HOME", "/workspace",
		"--setenv", "TMPDIR", "/tmp",
		"--setenv", "TERM", "xterm-256color",
		"--setenv", "COLORTERM", "truecolor",
		"--setenv", "LANG", "C.UTF-8",

		"--setenv",
		"ARCADE_CONTEXT_FILE",
		"/workspace/context.json",

		"--setenv",
		"ARCADE_SCORE_FILE",
		"/workspace/score.txt",

		"--", "/game",
	}

	if !reflect.DeepEqual(cmd.Args, expectedArgs) {
		t.Fatalf(
			"unexpected sandbox arguments:\ngot:  %q\nwant: %q",
			cmd.Args,
			expectedArgs,
		)
	}
}

func TestBuildLinuxCommandInvalidPaths(t *testing.T) {
	invalidPaths := []struct {
		name string
		path string
	}{
		{
			name: "empty",
			path: "",
		},
		{
			name: "relative",
			path: "bin/dino",
		},
		{
			name: "parent traversal",
			path: "/opt/games/../dino",
		},
		{
			name: "current directory component",
			path: "/opt/./dino",
		},
		{
			name: "duplicate separator",
			path: "/opt//dino",
		},
		{
			name: "root",
			path: "/",
		},
		{
			name: "null byte",
			path: "/opt/dino\x00",
		},
		{
			name: "option injection",
			path: "--ro-bind",
		},
	}

	for _, tt := range invalidPaths {
		t.Run("binary/"+tt.name, func(t *testing.T) {
			_, err := BuildLinuxCommand(Config{
				Binary:       tt.path,
				WorkspaceDir: "/tmp/arcade-game-123",
				Terminal:     "xterm-256color",
			})

			if err == nil {
				t.Fatal("invalid binary path accepted")
			}
		})

		t.Run("workspace/"+tt.name, func(t *testing.T) {
			_, err := BuildLinuxCommand(Config{
				Binary:       "/opt/arcadetty/games/dino",
				WorkspaceDir: tt.path,
				Terminal:     "xterm-256color",
			})

			if err == nil {
				t.Fatal("invalid workspace path accepted")
			}
		})
	}
}

func TestBuildLinuxCommandTerminalValidation(t *testing.T) {
	tests := []struct {
		name     string
		terminal string
		expected string
	}{
		{
			name:     "valid xterm",
			terminal: "xterm-256color",
			expected: "xterm-256color",
		},
		{
			name:     "valid screen",
			terminal: "screen-256color",
			expected: "screen-256color",
		},
		{
			name:     "valid ghostty",
			terminal: "xterm-ghostty",
			expected: "xterm-ghostty",
		},
		{
			name:     "empty",
			terminal: "",
			expected: "xterm-256color",
		},
		{
			name:     "whitespace",
			terminal: "invalid terminal",
			expected: "xterm-256color",
		},
		{
			name:     "newline",
			terminal: "xterm\nHOME=/root",
			expected: "xterm-256color",
		},
		{
			name:     "shell characters",
			terminal: "xterm;echo",
			expected: "xterm-256color",
		},
		{
			name:     "option injection",
			terminal: "--share-net",
			expected: "xterm-256color",
		},
		{
			name:     "too long",
			terminal: strings.Repeat("a", 65),
			expected: "xterm-256color",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd, err := BuildLinuxCommand(Config{
				Binary:       "/opt/arcadetty/games/dino",
				WorkspaceDir: "/tmp/arcade-game-123",
				Terminal:     tt.terminal,
			})
			if err != nil {
				t.Fatal(err)
			}

			value := findSandboxEnvironment(
				t,
				cmd.Args,
				"TERM",
			)

			if value != tt.expected {
				t.Fatalf(
					"unexpected TERM: got %q, want %q",
					value,
					tt.expected,
				)
			}
		})
	}
}

func TestBuildLinuxCommandIndependentArguments(t *testing.T) {
	cfg := Config{
		Binary:       "/opt/arcadetty/games/dino",
		WorkspaceDir: "/tmp/arcade-game-123",
		Terminal:     "xterm-256color",
	}

	first, err := BuildLinuxCommand(cfg)
	if err != nil {
		t.Fatal(err)
	}

	second, err := BuildLinuxCommand(cfg)
	if err != nil {
		t.Fatal(err)
	}

	first.Args[0] = "--share-net"

	if second.Args[0] != "--unshare-user" {
		t.Fatal("sandbox commands share argument storage")
	}
}

func findSandboxEnvironment(
	t *testing.T,
	args []string,
	key string,
) string {
	t.Helper()

	for i := 0; i+2 < len(args); i++ {
		if args[i] == "--setenv" &&
			args[i+1] == key {
			return args[i+2]
		}
	}

	t.Fatalf("missing sandbox environment variable: %s", key)

	return ""
}
