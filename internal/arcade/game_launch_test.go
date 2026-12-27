package arcade

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/process"
	"github.com/shubhom/arcadeTTY/internal/sandbox"
	"github.com/shubhom/arcadeTTY/internal/workspace"
)

type testSandboxLauncherFunc func(
	sandbox.Config,
) (sandbox.Command, error)

func (f testSandboxLauncherFunc) Build(
	cfg sandbox.Config,
) (sandbox.Command, error) {
	return f(cfg)
}

func TestServerSandboxInitialization(t *testing.T) {
	t.Setenv("ARCADE_ENV", "development")

	launcher, err := newGameSandboxLauncher(
		sandbox.NewLauncher,
	)
	if err != nil {
		t.Fatal(err)
	}

	if launcher == nil {
		t.Fatal("sandbox launcher was not initialized")
	}
}

func TestServerSandboxInitializationFailure(t *testing.T) {
	expectedErr := errors.New(
		"sandbox initialization failed",
	)

	launcher, err := newGameSandboxLauncher(
		func() (sandbox.Launcher, error) {
			return nil, expectedErr
		},
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("initialization error was lost: %v", err)
	}

	if launcher != nil {
		t.Fatal("launcher initialized despite failure")
	}
}

func TestServerSandboxNilLauncher(t *testing.T) {
	launcher, err := newGameSandboxLauncher(
		func() (sandbox.Launcher, error) {
			return nil, nil
		},
	)

	if err == nil {
		t.Fatal("nil launcher was accepted")
	}

	if launcher != nil {
		t.Fatal("unexpected launcher")
	}
}

func TestServerSandboxInvalidEnvironment(t *testing.T) {
	t.Setenv("ARCADE_ENV", "invalid")

	launcher, err := newGameSandboxLauncher(
		sandbox.NewLauncher,
	)

	if err == nil {
		t.Fatal("invalid environment was accepted")
	}

	if launcher != nil {
		t.Fatal("unexpected launcher")
	}
}

func newLaunchTestWorkspace(t *testing.T) *workspace.Workspace {
	t.Helper()

	w, err := workspace.New()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})

	return w
}

func TestPrepareGameProcessConfigDevelopment(t *testing.T) {
	w := newLaunchTestWorkspace(t)

	binary := "/opt/arcadetty/games/dino"

	cfg, err := prepareGameProcessConfig(
		sandbox.NewDevelopmentLauncher(),
		"development-game",
		binary,
		"xterm-256color",
		w,
		24,
		80,
	)
	if err != nil {
		t.Fatal(err)
	}

	expected := process.Config{
		ID:          "development-game",
		Binary:      binary,
		Env:         buildGameEnvironment("xterm-256color", w),
		WorkingDir:  w.Path(),
		Rows:        24,
		Cols:        80,
		GracePeriod: 3 * time.Second,
	}

	if !reflect.DeepEqual(cfg, expected) {
		t.Fatalf(
			"unexpected development configuration:\ngot:  %+v\nwant: %+v",
			cfg,
			expected,
		)
	}
}

func TestPrepareGameProcessConfigProduction(t *testing.T) {
	w := newLaunchTestWorkspace(t)

	binary := "/opt/arcadetty/games/dino"

	launcher := testSandboxLauncherFunc(
		func(cfg sandbox.Config) (sandbox.Command, error) {
			if cfg.Binary != binary {
				t.Fatal("incorrect game binary passed to launcher")
			}

			if cfg.WorkspaceDir != w.Path() {
				t.Fatal("incorrect workspace passed to launcher")
			}

			if cfg.Terminal != "screen-256color" {
				t.Fatal("incorrect terminal passed to launcher")
			}

			return sandbox.BuildLinuxCommand(cfg)
		},
	)

	cfg, err := prepareGameProcessConfig(
		launcher,
		"production-game",
		binary,
		"screen-256color",
		w,
		40,
		120,
	)
	if err != nil {
		t.Fatal(err)
	}

	expectedCommand, err := sandbox.BuildLinuxCommand(
		sandbox.Config{
			Binary:       binary,
			WorkspaceDir: w.Path(),
			Terminal:     "screen-256color",
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	expected := process.Config{
		ID:          "production-game",
		Binary:      expectedCommand.Binary,
		Args:        expectedCommand.Args,
		Env:         expectedCommand.Env,
		WorkingDir:  expectedCommand.WorkingDir,
		Rows:        40,
		Cols:        120,
		GracePeriod: 3 * time.Second,
	}

	if !reflect.DeepEqual(cfg, expected) {
		t.Fatalf(
			"unexpected production configuration:\ngot:  %+v\nwant: %+v",
			cfg,
			expected,
		)
	}

	if cfg.Binary != "/usr/bin/bwrap" {
		t.Fatal("production attempted direct game execution")
	}

	if cfg.Env == nil {
		t.Fatal("production environment must not be nil")
	}

	if len(cfg.Env) != 0 {
		t.Fatal("unexpected production launcher environment")
	}
}

func TestPrepareGameProcessConfigLauncherFailure(t *testing.T) {
	w := newLaunchTestWorkspace(t)

	expectedErr := errors.New(
		"sandbox command preparation failed",
	)

	launcher := testSandboxLauncherFunc(
		func(sandbox.Config) (sandbox.Command, error) {
			return sandbox.Command{}, expectedErr
		},
	)

	cfg, err := prepareGameProcessConfig(
		launcher,
		"failed-game",
		"/opt/arcadetty/games/dino",
		"xterm-256color",
		w,
		24,
		80,
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("launcher error was lost: %v", err)
	}

	if !reflect.DeepEqual(cfg, process.Config{}) {
		t.Fatal("failed launcher returned a process configuration")
	}
}

func TestPrepareGameProcessConfigInvalidLauncherOutput(t *testing.T) {
	w := newLaunchTestWorkspace(t)

	tests := []struct {
		name string
		cmd  sandbox.Command
	}{
		{
			name: "missing binary",
			cmd: sandbox.Command{
				WorkingDir: "/",
				Env:        []string{},
			},
		},
		{
			name: "relative binary",
			cmd: sandbox.Command{
				Binary:     "bwrap",
				WorkingDir: "/",
				Env:        []string{},
			},
		},
		{
			name: "missing working directory",
			cmd: sandbox.Command{
				Binary: "/usr/bin/bwrap",
				Env:    []string{},
			},
		},
		{
			name: "relative working directory",
			cmd: sandbox.Command{
				Binary:     "/usr/bin/bwrap",
				WorkingDir: ".",
				Env:        []string{},
			},
		},
		{
			name: "inherited environment",
			cmd: sandbox.Command{
				Binary:     "/usr/bin/bwrap",
				WorkingDir: "/",
				Env:        nil,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			launcher := testSandboxLauncherFunc(
				func(sandbox.Config) (sandbox.Command, error) {
					return tt.cmd, nil
				},
			)

			cfg, err := prepareGameProcessConfig(
				launcher,
				"invalid-game",
				"/opt/arcadetty/games/dino",
				"xterm-256color",
				w,
				24,
				80,
			)

			if err == nil {
				t.Fatal("invalid launcher output accepted")
			}

			if !reflect.DeepEqual(cfg, process.Config{}) {
				t.Fatal("invalid launcher returned a process configuration")
			}
		})
	}
}

func TestPrepareGameProcessConfigNilLauncher(t *testing.T) {
	w := newLaunchTestWorkspace(t)

	_, err := prepareGameProcessConfig(
		nil,
		"missing-launcher",
		"/opt/arcadetty/games/dino",
		"xterm-256color",
		w,
		24,
		80,
	)

	if err == nil {
		t.Fatal("missing launcher was accepted")
	}
}

func TestPrepareGameProcessConfigNilWorkspace(t *testing.T) {
	_, err := prepareGameProcessConfig(
		sandbox.NewDevelopmentLauncher(),
		"missing-workspace",
		"/opt/arcadetty/games/dino",
		"xterm-256color",
		nil,
		24,
		80,
	)

	if err == nil {
		t.Fatal("missing workspace was accepted")
	}
}
