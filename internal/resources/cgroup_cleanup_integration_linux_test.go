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
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestLinuxCgroupCleanupIntegration(t *testing.T) {
	if os.Getenv("ARCADE_CGROUP_INTEGRATION") != "1" {
		t.Skip("cgroup integration test is not enabled")
	}

	gamesPath, err := initializeHierarchy()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	groupPath, err := createGameCgroup(
		ctx,
		gamesPath,
		"cleanup-test",
		DefaultGameLimits(),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(),
			3*time.Second,
		)
		defer cancel()

		if err := killCgroup(groupPath); err != nil {
			t.Errorf("fallback termination: %v", err)
		}

		if err := removeCgroup(
			cleanupCtx,
			groupPath,
		); err != nil {
			t.Errorf("fallback cleanup: %v", err)
		}
	})

	group, err := openCgroupDirectory(groupPath)
	if err != nil {
		t.Fatal(err)
	}
	defer group.Close()

	// Create a parent, a regular child and a child
	// belonging to a separate session.
	cmd := exec.CommandContext(
		ctx,
		"/bin/sh",
		"-c",
		`
		/bin/sleep 60 &
		/usr/bin/setsid /bin/sleep 60 &
		wait
		`,
	)

	if err := configureCgroupPlacement(cmd, group); err != nil {
		t.Fatal(err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	waitDone := make(chan error, 1)

	go func() {
		waitDone <- cmd.Wait()
	}()

	reaped := false

	defer func() {
		if !reaped {
			_ = killCgroup(groupPath)
			_ = cmd.Process.Kill()

			select {
			case <-waitDone:
			case <-time.After(3 * time.Second):
				t.Error("test process was not reaped")
			}
		}
	}()

	parentPID := cmd.Process.Pid

	// Wait until both descendants have started.
	var processes []string

	for {
		if err := ctx.Err(); err != nil {
			t.Fatalf("wait for descendants: %v", err)
		}

		content, err := readCgroupFile(
			groupPath,
			"cgroup.procs",
		)
		if err != nil {
			t.Fatal(err)
		}

		processes = strings.Fields(content)

		if len(processes) == 3 {
			break
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Logf("game processes before termination: %v", processes)

	// Verify that one descendant actually belongs
	// to a different session.
	parentSession, err := readProcessSession(parentPID)
	if err != nil {
		t.Fatal(err)
	}

	for {
		if err := ctx.Err(); err != nil {
			t.Fatalf("wait for separate session: %v", err)
		}

		separateSession := false

		for _, value := range processes {
			pid, err := strconv.Atoi(value)
			if err != nil {
				t.Fatal(err)
			}

			if pid == parentPID {
				continue
			}

			session, err := readProcessSession(pid)
			if err != nil {
				t.Fatal(err)
			}

			if session != parentSession {
				separateSession = true
				t.Logf(
					"verified separate session: PID=%d SID=%d",
					pid,
					session,
				)
				break
			}
		}

		if separateSession {
			break
		}

		time.Sleep(10 * time.Millisecond)
	}

	// Verify the cgroup is populated.
	content, err := readCgroupFile(
		groupPath,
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
		t.Fatal("expected populated cgroup")
	}

	// Terminate the entire game cgroup.
	if err := killCgroup(groupPath); err != nil {
		t.Fatal(err)
	}

	t.Log("cgroup.kill successfully invoked")

	// Wait until all live processes have terminated.
	if err := waitCgroupEmpty(ctx, groupPath); err != nil {
		t.Fatal(err)
	}

	t.Log("all game processes terminated")

	// Verify that the main process was killed and reaped.
	select {
	case err := <-waitDone:
		reaped = true

		var exitErr *exec.ExitError

		if !errors.As(err, &exitErr) {
			t.Fatalf("unexpected process result: %v", err)
		}

		status, ok := exitErr.Sys().(syscall.WaitStatus)

		if !ok || !status.Signaled() ||
			status.Signal() != syscall.SIGKILL {
			t.Fatalf("unexpected exit status: %v", exitErr)
		}

	case <-ctx.Done():
		t.Fatal("main process was not reaped")
	}

	// Verify that no live processes remain.
	content, err = readCgroupFile(
		groupPath,
		"cgroup.procs",
	)
	if err != nil {
		t.Fatal(err)
	}

	if content != "" {
		t.Fatalf("remaining processes: %s", content)
	}

	// Verify that the backend was unaffected.
	serverPath := filepath.Join(
		filepath.Dir(gamesPath),
		"server",
	)

	content, err = readCgroupFile(
		serverPath,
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

	t.Log("backend process unaffected")

	// Remove the empty cgroup.
	if err := removeCgroup(ctx, groupPath); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(groupPath); !errors.Is(
		err,
		os.ErrNotExist,
	) {
		t.Fatalf("game cgroup still exists: %v", err)
	}

	// Verify repeated cleanup is safe.
	for i := 0; i < 10; i++ {
		if err := killCgroup(groupPath); err != nil {
			t.Fatal(err)
		}

		if err := removeCgroup(ctx, groupPath); err != nil {
			t.Fatal(err)
		}
	}

	t.Log("cgroup termination and cleanup verified")
}

func readProcessSession(pid int) (int, error) {
	return unix.Getsid(pid)
}
