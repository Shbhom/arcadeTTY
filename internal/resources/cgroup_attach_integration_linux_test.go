//go:build linux

package resources

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestLinuxAtomicPlacementIntegration(t *testing.T) {
	if os.Getenv("ARCADE_CGROUP_INTEGRATION") != "1" {
		t.Skip("cgroup integration test is not enabled")
	}

	gamesPath, err := initializeHierarchy()
	if err != nil {
		t.Fatalf("initialize hierarchy: %v", err)
	}

	tests := []struct {
		name   string
		usePTY bool
	}{
		{"regular_process", false},
		{"pty_process", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testAtomicPlacement(t, gamesPath, tt.name, tt.usePTY)
		})
	}
}

func testAtomicPlacement(
	t *testing.T,
	gamesPath string,
	id string,
	usePTY bool,
) {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	groupPath, err := createGameCgroup(
		ctx,
		gamesPath,
		id,
		DefaultGameLimits(),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := os.Remove(groupPath); err != nil {
			t.Errorf("remove game cgroup: %v", err)
		}
	})

	group, err := openCgroupDirectory(groupPath)
	if err != nil {
		t.Fatal(err)
	}
	defer group.Close()

	cmd := exec.CommandContext(
		ctx,
		"/bin/sleep",
		"30",
	)

	if err := configureCgroupPlacement(cmd, group); err != nil {
		t.Fatal(err)
	}

	if usePTY {
		master, err := pty.StartWithSize(
			cmd,
			&pty.Winsize{
				Rows: 24,
				Cols: 80,
			},
		)
		if err != nil {
			t.Fatalf("start PTY process: %v", err)
		}
		defer master.Close()
	} else {
		if err := cmd.Start(); err != nil {
			t.Fatalf("start process: %v", err)
		}
	}

	defer func() {
		if err := cmd.Process.Kill(); err != nil &&
			!errors.Is(err, os.ErrProcessDone) {
			t.Errorf("kill test process: %v", err)
		}

		_ = cmd.Wait()
	}()

	pid := cmd.Process.Pid

	t.Logf("started process PID=%d PTY=%t", pid, usePTY)

	// Verify membership through /proc.
	content, err := os.ReadFile(
		filepath.Join(
			"/proc",
			strconv.Itoa(pid),
			"cgroup",
		),
	)
	if err != nil {
		t.Fatal(err)
	}

	actualPath, err := parseCgroupPath(string(content))
	if err != nil {
		t.Fatal(err)
	}

	if actualPath != groupPath {
		t.Fatalf(
			"incorrect process cgroup: got %q, want %q",
			actualPath,
			groupPath,
		)
	}

	t.Logf("verified process membership: %s", actualPath)

	// Verify membership through the cgroup itself.
	processes, err := readCgroupFile(
		groupPath,
		"cgroup.procs",
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := validateExclusiveProcess(processes, pid); err != nil {
		t.Fatal(err)
	}

	// Ensure the game did not remain in the server cgroup.
	serverPath := filepath.Join(
		filepath.Dir(gamesPath),
		"server",
	)

	serverProcesses, err := readCgroupFile(
		serverPath,
		"cgroup.procs",
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, process := range strings.Fields(serverProcesses) {
		if process == strconv.Itoa(pid) {
			t.Fatal("game process found in server cgroup")
		}
	}

	// Verify that the backend remains in its own cgroup.
	if err := validateExclusiveProcess(
		serverProcesses,
		os.Getpid(),
	); err != nil {
		t.Fatal(err)
	}

	// Verify that the game limits remain active.
	if err := verifyAggregateLimits(
		groupPath,
		DefaultGameLimits(),
	); err != nil {
		t.Fatal(err)
	}

	t.Log("process placement and resource configuration verified")
}
