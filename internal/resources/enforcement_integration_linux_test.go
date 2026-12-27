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
)

func TestLinuxResourceEnforcementIntegration(t *testing.T) {
	if os.Getenv("ARCADE_CGROUP_INTEGRATION") != "1" {
		t.Skip("cgroup integration test is not enabled")
	}

	t.Setenv("ARCADE_ENV", "production")

	ctx, cancel := context.WithTimeout(
		context.Background(),
		45*time.Second,
	)
	defer cancel()

	controller, err := NewController()
	if err != nil {
		t.Fatal(err)
	}

	root := os.Getenv("ARCADE_CGROUP_ROOT")
	gamesPath := filepath.Join(root, "games")

	// An independent game must survive every
	// resource exhaustion scenario.
	sentinel := startControllerTestGame(
		t,
		ctx,
		controller,
		gamesPath,
		"sentinel",
	)

	tests := []struct {
		name         string
		script       string
		file         string
		counter      string
		wantKill     bool
		allowTimeout bool
	}{
		{
			name: "cpu",
			script: `
import time

deadline = time.monotonic() + 2

while time.monotonic() < deadline:
    pass
`,
			file:    "cpu.stat",
			counter: "nr_throttled",
		},
		{
			name: "memory-high",
			script: `
data = bytearray(40 * 1024 * 1024)

for i in range(0, len(data), 4096):
    data[i] = 1
`,
			file:         "memory.events",
			counter:      "high",
			allowTimeout: true,
		},
		{
			name: "memory-max",
			script: `
data = bytearray(80 * 1024 * 1024)

for i in range(0, len(data), 4096):
    data[i] = 1
`,
			file:     "memory.events",
			counter:  "oom_kill",
			wantKill: true,
		},
		{
			name: "pids",
			script: `
import errno
import subprocess

children = []
denied = False

try:
    for i in range(40):
        try:
            child = subprocess.Popen(
                ["/bin/sleep", "15"],
                stdin=subprocess.DEVNULL,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )

            children.append(child)

        except OSError as exc:
            if exc.errno != errno.EAGAIN:
                raise

            denied = True
            break

    if not denied:
        raise RuntimeError("PID limit was not enforced")

finally:
    for child in children:
        child.terminate()

    for child in children:
        child.wait()
`,
			file:    "pids.events",
			counter: "max",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := "enforcement-" + tt.name
			path := filepath.Join(gamesPath, id)

			limits := DefaultGameLimits()

			if tt.name == "memory-max" {
				// Isolate hard-limit enforcement
				// from earlier memory.high throttling.
				//
				// This adjustment applies only to
				// the integration test.
				limits.MemoryHighBytes = limits.MemoryMaxBytes
			}

			group, err := controller.Create(
				ctx,
				id,
				limits,
			)

			// Preserve cleanup responsibility even
			// if group creation fails partially.
			if group != nil {
				t.Cleanup(func() {
					cleanupCtx, cancel := context.WithTimeout(
						context.Background(),
						3*time.Second,
					)
					defer cancel()

					if err := group.Close(cleanupCtx); err != nil {
						t.Errorf(
							"group cleanup: %v",
							err,
						)
						return
					}

					assertGroupRemoved(t, path)
				})
			}

			if err != nil {
				t.Fatal(err)
			}

			if group == nil {
				t.Fatal("controller returned no group")
			}

			if err := verifyAggregateLimits(
				path,
				limits,
			); err != nil {
				t.Fatal(err)
			}

			probeTimeout := 8 * time.Second

			switch tt.name {
			case "memory-high":
				probeTimeout = 5 * time.Second

			case "memory-max":
				probeTimeout = 15 * time.Second
			}

			probeCtx, cancel := context.WithTimeout(
				ctx,
				probeTimeout,
			)
			defer cancel()

			cmd := exec.CommandContext(
				probeCtx,
				"/usr/bin/python3",
				"-I",
				"-S",
				"-c",
				tt.script,
			)

			if err := group.Attach(cmd); err != nil {
				t.Fatal(err)
			}

			output, runErr := cmd.CombinedOutput()

			// Capture memory enforcement statistics
			// before the resource group is removed.
			if strings.HasPrefix(tt.name, "memory-") {
				for _, file := range []string{
					"memory.events",
					"memory.current",
					"memory.peak",
					"cpu.stat",
				} {
					content, err := readCgroupFile(
						path,
						file,
					)
					if err != nil {
						t.Logf(
							"read %s: %v",
							file,
							err,
						)
						continue
					}

					t.Logf(
						"%s:\n%s",
						file,
						content,
					)
				}
			}

			// Only the memory.high workload may
			// legitimately exceed its probe timeout.
			//
			// Cancellation of the parent context
			// must never count as a successful test.
			allowedTimeout := tt.allowTimeout &&
				errors.Is(
					probeCtx.Err(),
					context.DeadlineExceeded,
				) &&
				ctx.Err() == nil

			if probeCtx.Err() != nil && !allowedTimeout {
				t.Fatalf(
					"probe timed out: %v",
					probeCtx.Err(),
				)
			}

			// Verify termination for the hard-memory
			// limit or an intentionally stopped
			// memory.high workload.
			if tt.wantKill || (allowedTimeout && runErr != nil) {
				var exitErr *exec.ExitError

				if !errors.As(runErr, &exitErr) {
					t.Fatalf(
						"expected killed process, got %v: %s",
						runErr,
						output,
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

			} else if runErr != nil {
				t.Fatalf(
					"probe failed: %v: %s",
					runErr,
					output,
				)
			}

			// An expected exit status or timeout
			// is insufficient by itself. The kernel
			// must report actual enforcement events.
			value := readEnforcementCounter(
				t,
				path,
				tt.file,
				tt.counter,
			)

			if value == 0 {
				t.Fatalf(
					"no enforcement events: %s/%s",
					tt.file,
					tt.counter,
				)
			}

			if tt.name == "memory-high" {
				oomKills := readEnforcementCounter(
					t,
					path,
					"memory.events",
					"oom_kill",
				)

				if oomKills != 0 {
					t.Fatal(
						"memory.high probe unexpectedly triggered OOM",
					)
				}

				t.Log(
					"memory.high throttling verified without OOM termination",
				)
			}

			if tt.name == "memory-max" {
				maxEvents := readEnforcementCounter(
					t,
					path,
					"memory.events",
					"max",
				)

				if maxEvents == 0 {
					t.Fatal(
						"OOM termination occurred without a memory.max event",
					)
				}

				t.Log(
					"memory.max enforcement verified through OOM termination",
				)
			}

			t.Logf(
				"%s enforcement verified: %s=%d",
				tt.name,
				tt.counter,
				value,
			)
		})

		// Resource exhaustion in one game must
		// not affect an independent game.
		select {
		case <-sentinel.done:
			t.Fatal(
				"independent game terminated unexpectedly",
			)

		default:
		}

		verifyTestGameMembership(t, sentinel)

		t.Logf(
			"independent game unaffected by %s probe",
			tt.name,
		)
	}

	if err := sentinel.group.Close(ctx); err != nil {
		t.Fatal(err)
	}

	waitForKilledGame(t, ctx, sentinel)
	assertGroupRemoved(t, sentinel.path)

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
					"remaining cgroup: %s",
					entry.Name(),
				)
			}
		}
	})
}

func readEnforcementCounter(
	t *testing.T,
	path, file, key string,
) uint64 {
	t.Helper()

	content, err := readCgroupFile(
		path,
		file,
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, line := range strings.Split(string(content), "\n") {
		fields := strings.Fields(line)

		if len(fields) != 2 || fields[0] != key {
			continue
		}

		value, err := strconv.ParseUint(
			fields[1],
			10,
			64,
		)
		if err != nil {
			t.Fatal(err)
		}

		return value
	}

	t.Fatalf(
		"counter %q missing from %s",
		key,
		file,
	)

	return 0
}
