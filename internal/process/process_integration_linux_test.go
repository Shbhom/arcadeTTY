//go:build linux

package process

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/resources"
	"github.com/shubhom/arcadeTTY/internal/testutil"
	"golang.org/x/sys/unix"
)

func TestLinuxProcessLifecycleIntegration(t *testing.T) {
	if os.Getenv("ARCADE_CGROUP_INTEGRATION") != "1" {
		t.Skip("cgroup integration test is not enabled")
	}

	t.Setenv("ARCADE_ENV", "production")

	ctx, cancel := context.WithTimeout(
		context.Background(),
		20*time.Second,
	)
	defer cancel()

	controller, err := resources.NewController()
	if err != nil {
		t.Fatalf("initialize controller: %v", err)
	}

	manager, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(),
			10*time.Second,
		)
		defer cancel()

		if err := manager.Shutdown(cleanupCtx); err != nil {
			t.Errorf("fallback manager shutdown: %v", err)
		}
	})

	root := os.Getenv("ARCADE_CGROUP_ROOT")
	gamesPath := filepath.Join(root, "games")

	firstPath := filepath.Join(gamesPath, "game-001")
	secondPath := filepath.Join(gamesPath, "game-002")

	firstCtx, cancelFirst := context.WithCancel(ctx)
	defer cancelFirst()

	secondCtx, cancelSecond := context.WithCancel(ctx)
	defer cancelSecond()

	first := startIntegrationGame(
		t, firstCtx, manager, firstPath, "game-001",
	)

	second := startIntegrationGame(
		t, secondCtx, manager, secondPath, "game-002",
	)

	t.Run("manager registration", func(t *testing.T) {
		if manager.Count() != 2 {
			t.Fatalf(
				"expected two registered games, got %d",
				manager.Count(),
			)
		}

		for _, p := range []*Process{first, second} {
			current, exists := manager.Get(p.Info().ID)

			if !exists || current != p {
				t.Fatalf(
					"process %s is not registered correctly",
					p.Info().ID,
				)
			}
		}
	})

	t.Run("resource limits", func(t *testing.T) {
		verifyIntegrationGameLimits(t, firstPath)
		verifyIntegrationGameLimits(t, secondPath)
	})

	t.Run("descendant placement", func(t *testing.T) {
		verifyIntegrationDescendants(t, first, firstPath)
		verifyIntegrationDescendants(t, second, secondPath)
	})

	t.Run("resource descriptors allocated", func(t *testing.T) {
		if count := countIntegrationGroupDescriptors(
			t, firstPath,
		); count != 1 {
			t.Fatalf(
				"expected one first-game descriptor, got %d",
				count,
			)
		}

		if count := countIntegrationGroupDescriptors(
			t, secondPath,
		); count != 1 {
			t.Fatalf(
				"expected one second-game descriptor, got %d",
				count,
			)
		}
	})

	t.Run("concurrent first game cleanup", func(t *testing.T) {
		var wg sync.WaitGroup

		start := make(chan struct{})

		for i := 0; i < 10; i++ {
			wg.Add(2)

			go func() {
				defer wg.Done()
				<-start

				if err := first.Stop(); err != nil {
					t.Errorf("stop first game: %v", err)
				}
			}()

			go func() {
				defer wg.Done()
				<-start

				if err := first.Close(); err != nil {
					t.Errorf("close first game: %v", err)
				}
			}()
		}

		wg.Add(1)

		go func() {
			defer wg.Done()
			<-start

			cancelFirst()
		}()

		close(start)

		wg.Wait()

		verifyIntegrationGameCleanup(
			t, manager, first, firstPath,
		)
	})

	t.Run("second game remains active", func(t *testing.T) {
		select {
		case <-second.Done():
			t.Fatal("second game terminated unexpectedly")
		default:
		}

		if manager.Count() != 1 {
			t.Fatalf(
				"expected one registered game, got %d",
				manager.Count(),
			)
		}

		verifyIntegrationDescendants(t, second, secondPath)
		verifyIntegrationGameLimits(t, secondPath)

		if count := countIntegrationGroupDescriptors(
			t, secondPath,
		); count != 1 {
			t.Fatalf(
				"second game descriptor was affected: %d",
				count,
			)
		}
	})

	t.Run("second game context cancellation", func(t *testing.T) {
		cancelSecond()

		// Cancellation must terminate the main process
		// without an explicit Stop or Close call.
		if _, err := second.WaitContext(ctx); err != nil {
			t.Fatalf("wait for cancelled game: %v", err)
		}

		if err := second.Close(); err != nil {
			t.Fatalf("close cancelled game: %v", err)
		}

		verifyIntegrationGameCleanup(
			t, manager, second, secondPath,
		)
	})

	t.Run("repeated cleanup", func(t *testing.T) {
		for _, p := range []*Process{first, second} {
			for i := 0; i < 10; i++ {
				if err := p.Stop(); err != nil {
					t.Fatal(err)
				}

				if err := p.Close(); err != nil {
					t.Fatal(err)
				}
			}
		}
	})

	t.Run("backend unaffected", func(t *testing.T) {
		content, err := os.ReadFile(
			filepath.Join(root, "server", "cgroup.procs"),
		)
		if err != nil {
			t.Fatal(err)
		}

		processes := strings.Fields(string(content))

		if len(processes) != 1 ||
			processes[0] != strconv.Itoa(os.Getpid()) {
			t.Fatalf(
				"unexpected backend cgroup membership: %v",
				processes,
			)
		}
	})

	t.Run("no remaining game resources", func(t *testing.T) {
		if manager.Count() != 0 {
			t.Fatalf(
				"remaining registered games: %d",
				manager.Count(),
			)
		}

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

	t.Log("production process lifecycle verified")
}

func startIntegrationGame(
	t *testing.T,
	ctx context.Context,
	manager *Manager,
	groupPath string,
	id string,
) *Process {
	t.Helper()

	expectedMembership := "0::" +
		strings.TrimPrefix(groupPath, "/sys/fs/cgroup")

	p, err := manager.Start(
		ctx,
		Config{
			ID:     id,
			Binary: "/bin/sh",
			Args: []string{
				"-c",
				`
				IFS= read -r membership < /proc/self/cgroup

				[ "$membership" = "$1" ] || exit 91

				/bin/sleep 60 &
				/usr/bin/setsid /bin/sleep 60 &
				wait
				`,
				"arcade-integration",
				expectedMembership,
			},
			Rows:        24,
			Cols:        80,
			GracePeriod: 100 * time.Millisecond,
		},
	)
	if err != nil {
		t.Fatalf("start game %s: %v", id, err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Errorf("fallback game cleanup: %v", err)
		}
	})

	t.Logf(
		"started game %s PID=%d",
		id,
		p.Info().PID,
	)

	return p
}

func verifyIntegrationGameLimits(
	t *testing.T,
	groupPath string,
) {
	t.Helper()

	limits := resources.DefaultGameLimits()

	expected := map[string]string{
		"cpu.max": strconv.FormatInt(
			limits.CPUQuotaPercent*1000, 10,
		) + " 100000",

		"memory.high": strconv.FormatInt(
			limits.MemoryHighBytes, 10,
		),

		"memory.max": strconv.FormatInt(
			limits.MemoryMaxBytes, 10,
		),

		"memory.swap.max": strconv.FormatInt(
			limits.SwapMaxBytes, 10,
		),

		"pids.max": strconv.FormatInt(
			limits.TasksMax, 10,
		),

		"memory.oom.group": "1",
	}

	for name, want := range expected {
		content, err := os.ReadFile(
			filepath.Join(groupPath, name),
		)
		if err != nil {
			t.Fatal(err)
		}

		got := strings.TrimSpace(string(content))

		if got != want {
			t.Errorf(
				"%s: expected %q, got %q",
				name,
				want,
				got,
			)
		}
	}
}

func verifyIntegrationDescendants(
	t *testing.T,
	p *Process,
	groupPath string,
) {
	t.Helper()

	parentPID := p.Info().PID

	parentSession, err := unix.Getsid(parentPID)
	if err != nil {
		t.Fatal(err)
	}

	var processes []string

	ready := testutil.WaitUntil(
		3*time.Second,
		func() bool {
			content, err := os.ReadFile(
				filepath.Join(groupPath, "cgroup.procs"),
			)
			if err != nil {
				return false
			}

			processes = strings.Fields(string(content))

			if len(processes) != 3 {
				return false
			}

			parentFound := false
			regularChildren := 0
			separateChildren := 0

			for _, value := range processes {
				pid, err := strconv.Atoi(value)
				if err != nil {
					return false
				}

				if pid == parentPID {
					parentFound = true
					continue
				}

				session, err := unix.Getsid(pid)
				if err != nil {
					return false
				}

				if session == parentSession {
					regularChildren++
				} else {
					separateChildren++
				}
			}

			return parentFound &&
				regularChildren == 1 &&
				separateChildren == 1
		},
	)

	if !ready {
		t.Fatalf(
			"expected parent and two descendants in %s; got %v",
			groupPath,
			processes,
		)
	}

	expected := "0::" +
		strings.TrimPrefix(groupPath, "/sys/fs/cgroup")

	for _, pid := range processes {
		content, err := os.ReadFile(
			filepath.Join("/proc", pid, "cgroup"),
		)
		if err != nil {
			t.Fatal(err)
		}

		if strings.TrimSpace(string(content)) != expected {
			t.Fatalf(
				"PID %s has unexpected cgroup membership: %s",
				pid,
				content,
			)
		}
	}

	t.Logf(
		"verified game %s processes=%v with separate session",
		p.Info().ID,
		processes,
	)
}

func countIntegrationGroupDescriptors(
	t *testing.T,
	groupPath string,
) int {
	t.Helper()

	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}

	count := 0

	for _, entry := range entries {
		target, err := os.Readlink(
			filepath.Join("/proc/self/fd", entry.Name()),
		)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		if err != nil {
			t.Fatal(err)
		}

		if target == groupPath ||
			target == groupPath+" (deleted)" {
			count++
		}
	}

	return count
}

func verifyIntegrationGameCleanup(
	t *testing.T,
	manager *Manager,
	p *Process,
	groupPath string,
) {
	t.Helper()

	select {
	case <-p.Done():
	default:
		t.Fatal("main process was not reaped")
	}

	select {
	case <-p.CleanupDone():
	default:
		t.Fatal("cleanup completion was not published")
	}

	if p.Info().State != StateExited {
		t.Fatalf(
			"unexpected final process state: %v",
			p.Info().State,
		)
	}

	if _, err := os.Stat(groupPath); !errors.Is(
		err,
		os.ErrNotExist,
	) {
		t.Fatalf("game cgroup was not removed: %v", err)
	}

	if count := countIntegrationGroupDescriptors(
		t, groupPath,
	); count != 0 {
		t.Fatalf(
			"remaining cgroup descriptors: %d",
			count,
		)
	}

	if fd := p.PTY().Fd(); fd != ^uintptr(0) {
		t.Fatalf("PTY descriptor remains open: %d", fd)
	}

	removed := testutil.WaitUntil(
		3*time.Second,
		func() bool {
			_, exists := manager.Get(p.Info().ID)
			return !exists
		},
	)

	if !removed {
		t.Fatal("process was not deregistered")
	}

	t.Logf(
		"game %s terminated, reaped, cleaned and deregistered",
		p.Info().ID,
	)
}
