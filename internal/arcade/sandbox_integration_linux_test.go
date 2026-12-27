//go:build linux

package arcade

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/process"
	"github.com/shubhom/arcadeTTY/internal/resources"
	"github.com/shubhom/arcadeTTY/internal/sandbox"
	"github.com/shubhom/arcadeTTY/internal/workspace"
	"golang.org/x/sys/unix"
)

func TestLinuxSandboxSecurityIntegration(t *testing.T) {
	if os.Getenv("ARCADE_SANDBOX_INTEGRATION") != "1" {
		t.Skip("sandbox integration test is not enabled")
	}

	if os.Getenv("ARCADE_ENV") != "production" {
		t.Fatal("production environment is required")
	}

	if os.Geteuid() == 0 {
		t.Fatal("test must not run as root")
	}

	const root = "/sys/fs/cgroup/system.slice/" +
		"arcadetty-sandbox-integration.service"

	if os.Getenv("ARCADE_CGROUP_ROOT") != root {
		t.Fatal("dedicated integration cgroup is required")
	}

	const binary = "/opt/arcadetty/test-tools/sandbox-probe"

	if _, err := os.Stat(binary); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		20*time.Second,
	)
	defer cancel()

	// A harmless environment variable that must not
	// be inherited by the sandboxed process.
	t.Setenv("ARCADE_TEST_SECRET", "integration-canary")

	launcher, err := newGameSandboxLauncher(
		sandbox.NewLauncher,
	)
	if err != nil {
		t.Fatal(err)
	}

	controller, err := resources.NewController()
	if err != nil {
		t.Fatal(err)
	}

	manager, err := process.NewManagerWithController(
		controller,
	)
	if err != nil {
		t.Fatal(err)
	}

	// Create a separate host directory representing
	// resources the sandbox must not access.
	canary := filepath.Join(
		t.TempDir(),
		"host-canary.txt",
	)

	const canaryContent = "outside-sandbox"

	if err := os.WriteFile(
		canary,
		[]byte(canaryContent),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	// Keep a sensitive-looking but harmless host file
	// open while launching the sandbox.
	canaryFile, err := os.Open(canary)
	if err != nil {
		t.Fatal(err)
	}
	defer canaryFile.Close()

	flags, err := unix.FcntlInt(
		canaryFile.Fd(),
		unix.F_GETFD,
		0,
	)
	if err != nil {
		t.Fatal(err)
	}

	if flags&unix.FD_CLOEXEC == 0 {
		t.Fatal("host canary is missing close-on-exec")
	}

	t.Log("host canary descriptor open with FD_CLOEXEC")

	// A real host listener, restricted to loopback.
	// No external network traffic is involved.
	listener, err := net.Listen(
		"tcp4",
		"127.0.0.1:0",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	w, err := workspace.New()
	if err != nil {
		t.Fatal(err)
	}

	workspacePath := w.Path()

	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(),
			15*time.Second,
		)
		defer cancel()

		if err := manager.Shutdown(cleanupCtx); err != nil {
			t.Errorf(
				"manager cleanup failed; retaining workspace %s: %v",
				workspacePath,
				err,
			)
			return
		}

		if err := w.Close(); err != nil {
			t.Errorf("workspace cleanup: %v", err)
		}
	})

	if err := w.WriteContext(map[string]any{
		"hostCanary": canary,
		"hostPID":    os.Getpid(),
		"hostAddr":   listener.Addr().String(),
	}); err != nil {
		t.Fatal(err)
	}

	const id = "sandbox-security-probe"

	cfg, err := prepareGameProcessConfig(
		launcher,
		id,
		binary,
		"xterm-256color",
		w,
		24,
		80,
	)
	if err != nil {
		t.Fatal(err)
	}

	p, err := manager.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	t.Logf("sandbox probe started: PID=%d", p.Info().PID)

	// Drain the terminal while the probe executes.
	outputDone := make(chan struct{})

	go func() {
		defer close(outputDone)

		_, _ = io.Copy(io.Discard, p.PTY())
	}()

	result, waitErr := p.WaitContext(ctx)

	closeErr := p.Close()

	select {
	case <-outputDone:
	case <-time.After(time.Second):
		t.Error("terminal reader did not terminate")
	}

	if closeErr != nil {
		t.Fatalf("process cleanup failed: %v", closeErr)
	}

	report, reportErr := os.ReadFile(
		filepath.Join(
			workspacePath,
			"probe-report.txt",
		),
	)

	if reportErr == nil {
		t.Logf("sandbox security report:\n%s", report)
	}

	if waitErr != nil {
		t.Fatal(waitErr)
	}

	if result.Err != nil {
		t.Fatalf(
			"sandbox probe failed: %v",
			result.Err,
		)
	}

	if result.ExitCode != 0 {
		t.Fatalf(
			"unexpected exit code: %d",
			result.ExitCode,
		)
	}

	if reportErr != nil {
		t.Fatal(reportErr)
	}

	score, err := w.ReadScore()
	if err != nil {
		t.Fatal(err)
	}

	if score != 12345 {
		t.Fatalf(
			"unexpected probe score: %d",
			score,
		)
	}

	t.Log("sandbox score communication verified")

	content, err := os.ReadFile(canary)
	if err != nil {
		t.Fatal(err)
	}

	if string(content) != canaryContent {
		t.Fatal("host canary was modified")
	}

	t.Log("host canary unaffected")

	groupPath := filepath.Join(
		root,
		"games",
		id,
	)

	if _, err := os.Lstat(groupPath); !errors.Is(
		err,
		os.ErrNotExist,
	) {
		t.Fatalf("game cgroup remains: %v", err)
	}

	if err := manager.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	if manager.Count() != 0 {
		t.Fatal("process registry is not empty")
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(workspacePath); !errors.Is(
		err,
		os.ErrNotExist,
	) {
		t.Fatalf("workspace remains: %v", err)
	}

	t.Log("sandbox process and workspace cleanup verified")
}
