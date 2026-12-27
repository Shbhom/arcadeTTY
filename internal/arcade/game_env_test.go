package arcade

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/process"
	"github.com/shubhom/arcadeTTY/internal/workspace"
)

func TestBuildGameEnvironment(t *testing.T) {
	w, err := workspace.New()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})

	tests := []struct {
		name string
		term string
		want string
	}{
		{"valid xterm", "xterm-256color", "xterm-256color"},
		{"valid screen", "screen-256color", "screen-256color"},
		{"valid tmux", "tmux-256color", "tmux-256color"},
		{"valid vt100", "vt100", "vt100"},
		{"empty terminal", "", "xterm-256color"},
		{"invalid whitespace", "xterm test", "xterm-256color"},
		{"invalid newline", "xterm\nSECRET=value", "xterm-256color"},
		{"invalid equals", "TERM=value", "xterm-256color"},
		{"invalid null byte", "xterm\x00", "xterm-256color"},
		{"invalid path", "../../xterm", "xterm-256color"},
		{"maximum length", strings.Repeat("a", 64), strings.Repeat("a", 64)},
		{"oversized terminal", strings.Repeat("a", 65), "xterm-256color"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildGameEnvironment(tt.term, w)

			want := []string{
				"TERM=" + tt.want,
				"COLORTERM=truecolor",
				"LANG=C.UTF-8",
				"HOME=" + w.Path(),
				"TMPDIR=" + w.Path(),
				"ARCADE_SCORE_FILE=" + w.ScorePath(),
				"ARCADE_CONTEXT_FILE=" + w.ContextPath(),
			}

			if !reflect.DeepEqual(got, want) {
				t.Fatalf(
					"unexpected environment:\ngot:  %q\nwant: %q",
					got,
					want,
				)
			}
		})
	}
}

func TestGameEnvironmentIsolation(t *testing.T) {
	secrets := []string{
		"DATABASE_URL",
		"OPENAI_API_KEY",
		"AWS_ACCESS_KEY_ID",
		"AWS_SECRET_ACCESS_KEY",
		"SSH_AUTH_SOCK",
		"GITHUB_TOKEN",
		"ARCADE_DB",
		"ARCADE_HOST_KEY",
		"ARCADE_GAMES_DIR",
		"LD_PRELOAD",
		"DYLD_INSERT_LIBRARIES",
		"PATH",
	}

	for _, key := range secrets {
		t.Setenv(key, "test-sensitive-value")
	}

	w, err := workspace.New()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})

	expected := buildGameEnvironment("xterm-256color", w)

	// Inspect the environment of an actual child process.
	// Use an absolute executable path because PATH is excluded.
	cmd := exec.Command("/usr/bin/env")
	cmd.Env = expected

	output, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}

	actual := make(map[string]string)

	for _, line := range strings.Split(
		strings.TrimSuffix(string(output), "\n"),
		"\n",
	) {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("invalid environment entry: %q", line)
		}

		if _, exists := actual[key]; exists {
			t.Fatalf("duplicate environment variable: %s", key)
		}

		actual[key] = value
	}

	for _, key := range secrets {
		if _, exists := actual[key]; exists {
			t.Errorf("sensitive variable leaked: %s", key)
		}
	}

	for _, entry := range expected {
		key, value, _ := strings.Cut(entry, "=")

		got, exists := actual[key]
		if !exists || got != value {
			t.Errorf("missing or incorrect variable: %s", key)
		}
	}

	if len(actual) != len(expected) {
		t.Errorf(
			"unexpected environment size: got %d, want %d",
			len(actual),
			len(expected),
		)
	}
}

func TestManagedGameEnvironmentIsolation(t *testing.T) {
	t.Setenv("ARCADE_TEST_SECRET", "must-not-leak")
	t.Setenv("DATABASE_URL", "fake-database-secret")
	t.Setenv("SSH_AUTH_SOCK", "/fake/ssh-agent.sock")

	w, err := workspace.New()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	outputPath := w.Path() + "/environment.txt"

	manager := process.NewManager()

	p, err := manager.Start(ctx, process.Config{
		ID:     t.Name(),
		Binary: "/bin/sh",
		Args: []string{
			"-c",
			`/usr/bin/env > "$1"`,
			"env-test",
			outputPath,
		},
		Env:         buildGameEnvironment("xterm-256color", w),
		Rows:        24,
		Cols:        80,
		GracePeriod: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})

	result, err := p.WaitContext(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if result.Err != nil {
		t.Fatal(result.Err)
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}

	actual := make(map[string]string)

	for _, line := range strings.Split(
		strings.TrimSpace(string(data)), "\n",
	) {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			actual[key] = value
		}
	}

	for _, key := range []string{
		"ARCADE_TEST_SECRET",
		"DATABASE_URL",
		"SSH_AUTH_SOCK",
	} {
		if _, exists := actual[key]; exists {
			t.Errorf("sensitive variable leaked: %s", key)
		}
	}

	for _, entry := range buildGameEnvironment(
		"xterm-256color", w,
	) {
		key, value, _ := strings.Cut(entry, "=")

		if got, exists := actual[key]; !exists || got != value {
			t.Errorf("missing or incorrect variable: %s", key)
		}
	}

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestManagedGameWorkingDirectory(t *testing.T) {
	w, err := workspace.New()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	manager := process.NewManager()

	p, err := manager.Start(ctx, process.Config{
		ID:          t.Name(),
		Binary:      "/bin/sh",
		Args:        []string{"-c", "pwd -P > cwd.txt"},
		Env:         buildGameEnvironment("xterm-256color", w),
		WorkingDir:  w.Path(),
		Rows:        24,
		Cols:        80,
		GracePeriod: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})

	result, err := p.WaitContext(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if result.Err != nil {
		t.Fatal(result.Err)
	}

	data, err := os.ReadFile(
		filepath.Join(w.Path(), "cwd.txt"),
	)
	if err != nil {
		t.Fatal(err)
	}

	expected, err := filepath.EvalSymlinks(w.Path())
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.TrimSpace(string(data)); got != expected {
		t.Fatalf(
			"unexpected working directory: got %q, want %q",
			got, expected,
		)
	}

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}
