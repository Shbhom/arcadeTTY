//go:build linux

package resources

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestLinuxControllerLifecycleIntegration(t *testing.T) {
	if os.Getenv("ARCADE_CGROUP_INTEGRATION") != "1" {
		t.Skip("cgroup integration test is not enabled")
	}

	t.Setenv("ARCADE_ENV", "production")

	ctx, cancel := context.WithTimeout(
		context.Background(),
		15*time.Second,
	)
	defer cancel()

	controller, err := NewController()
	if err != nil {
		t.Fatalf("initialize controller: %v", err)
	}

	t.Log("production controller initialized")

	root := os.Getenv("ARCADE_CGROUP_ROOT")
	gamesPath := filepath.Join(root, "games")

	first := startControllerTestGame(
		t, ctx, controller, gamesPath, "game-001",
	)

	second := startControllerTestGame(
		t, ctx, controller, gamesPath, "game-002",
	)

	t.Run("duplicate group rejected", func(t *testing.T) {
		_, err := controller.Create(
			ctx,
			"game-001",
			DefaultGameLimits(),
		)

		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("terminate first game", func(t *testing.T) {
		if err := first.group.Kill(); err != nil {
			t.Fatal(err)
		}

		waitForKilledGame(t, ctx, first)

		if err := first.group.Close(ctx); err != nil {
			t.Fatal(err)
		}

		assertGroupRemoved(t, first.path)
	})

	t.Run("second game remains active", func(t *testing.T) {
		select {
		case <-second.done:
			t.Fatal("second game terminated unexpectedly")
		default:
		}

		content, err := readCgroupFile(
			second.path,
			"cgroup.events",
		)
		if err != nil {
			t.Fatal(err)
		}

		populated, err := parseCgroupPopulated(content)
		if err != nil {
			t.Fatal(err)
		}

		if !populated {
			t.Fatal("second game cgroup is empty")
		}

		verifyTestGameMembership(t, second)
	})

	t.Run("close terminates second game", func(t *testing.T) {
		// Close must terminate a running game even
		// without an explicit Kill call.
		if err := second.group.Close(ctx); err != nil {
			t.Fatal(err)
		}

		waitForKilledGame(t, ctx, second)
		assertGroupRemoved(t, second.path)
	})

	t.Run("repeated cleanup", func(t *testing.T) {
		for _, game := range []*controllerTestGame{
			first, second,
		} {
			for i := 0; i < 10; i++ {
				if err := game.group.Kill(); err != nil {
					t.Fatal(err)
				}

				if err := game.group.Close(ctx); err != nil {
					t.Fatal(err)
				}
			}
		}
	})

	t.Run("closed group rejects attachment", func(t *testing.T) {
		cmd := exec.Command("/bin/true")

		if err := first.group.Attach(cmd); err == nil {
			t.Fatal("closed group accepted attachment")
		}
	})

	t.Run("group ID reuse", func(t *testing.T) {
		replacement := startControllerTestGame(
			t,
			ctx,
			controller,
			gamesPath,
			"game-001",
		)

		// Old handles must not affect a replacement
		// group using the same ID.
		if err := first.group.Kill(); err != nil {
			t.Fatal(err)
		}

		if err := first.group.Close(ctx); err != nil {
			t.Fatal(err)
		}

		verifyTestGameMembership(t, replacement)

		if err := replacement.group.Close(ctx); err != nil {
			t.Fatal(err)
		}

		waitForKilledGame(t, ctx, replacement)
		assertGroupRemoved(t, replacement.path)
	})

	t.Run("backend unaffected", func(t *testing.T) {
		content, err := readCgroupFile(
			filepath.Join(root, "server"),
			"cgroup.procs",
		)
		if err != nil {
			t.Fatal(err)
		}

		if err := validateExclusiveProcess(
			content,
			os.Getpid(),
		); err != nil {
			t.Fatal(err)
		}

		if err := verifyAggregateLimits(
			root,
			DefaultServerLimits(),
		); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("no remaining game cgroups", func(t *testing.T) {
		entries, err := os.ReadDir(gamesPath)
		if err != nil {
			t.Fatal(err)
		}

		for _, entry := range entries {
			if entry.IsDir() {
				t.Errorf(
					"remaining game cgroup: %s",
					entry.Name(),
				)
			}
		}
	})

	t.Log("production controller lifecycle verified")
}

type controllerTestGame struct {
	group   Group
	path    string
	cmd     *exec.Cmd
	done    chan struct{}
	waitErr error
}

func startControllerTestGame(
	t *testing.T,
	ctx context.Context,
	controller Controller,
	gamesPath string,
	id string,
) *controllerTestGame {
	t.Helper()

	group, err := controller.Create(
		ctx,
		id,
		DefaultGameLimits(),
	)
	if err != nil {
		t.Fatal(err)
	}

	game := &controllerTestGame{
		group: group,
		path:  filepath.Join(gamesPath, id),
		done:  make(chan struct{}),
	}

	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(),
			3*time.Second,
		)
		defer cancel()

		if err := group.Close(cleanupCtx); err != nil {
			t.Errorf("fallback group cleanup: %v", err)
		}

		if game.cmd != nil && game.cmd.Process != nil {
			_ = game.cmd.Process.Kill()

			select {
			case <-game.done:
			case <-cleanupCtx.Done():
				t.Error("test process was not reaped")
			}
		}
	})

	cmd := exec.CommandContext(
		ctx,
		"/bin/sleep",
		"60",
	)

	if err := group.Attach(cmd); err != nil {
		t.Fatal(err)
	}

	master, err := pty.StartWithSize(
		cmd,
		&pty.Winsize{
			Rows: 24,
			Cols: 80,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	game.cmd = cmd

	t.Cleanup(func() {
		_ = master.Close()
	})

	go func() {
		game.waitErr = cmd.Wait()
		close(game.done)
	}()

	verifyTestGameMembership(t, game)

	if err := verifyAggregateLimits(
		game.path,
		DefaultGameLimits(),
	); err != nil {
		t.Fatal(err)
	}

	t.Logf(
		"started game %s PID=%d",
		id,
		cmd.Process.Pid,
	)

	return game
}

func verifyTestGameMembership(
	t *testing.T,
	game *controllerTestGame,
) {
	t.Helper()

	content, err := os.ReadFile(
		filepath.Join(
			"/proc",
			strconv.Itoa(game.cmd.Process.Pid),
			"cgroup",
		),
	)
	if err != nil {
		t.Fatal(err)
	}

	actual, err := parseCgroupPath(string(content))
	if err != nil {
		t.Fatal(err)
	}

	if actual != game.path {
		t.Fatalf(
			"unexpected process cgroup: got %q, want %q",
			actual,
			game.path,
		)
	}

	processes, err := readCgroupFile(
		game.path,
		"cgroup.procs",
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := validateExclusiveProcess(
		processes,
		game.cmd.Process.Pid,
	); err != nil {
		t.Fatal(err)
	}
}

func waitForKilledGame(
	t *testing.T,
	ctx context.Context,
	game *controllerTestGame,
) {
	t.Helper()

	select {
	case <-game.done:
		var exitErr *exec.ExitError

		if !errors.As(game.waitErr, &exitErr) {
			t.Fatalf(
				"unexpected process result: %v",
				game.waitErr,
			)
		}

		status, ok := exitErr.Sys().(syscall.WaitStatus)

		if !ok ||
			!status.Signaled() ||
			status.Signal() != syscall.SIGKILL {
			t.Fatalf(
				"unexpected process exit status: %v",
				exitErr,
			)
		}

	case <-ctx.Done():
		t.Fatal("game process was not reaped")
	}
}

func assertGroupRemoved(t *testing.T, path string) {
	t.Helper()

	if _, err := os.Stat(path); !errors.Is(
		err,
		os.ErrNotExist,
	) {
		t.Fatalf("cgroup was not removed: %v", err)
	}
}
