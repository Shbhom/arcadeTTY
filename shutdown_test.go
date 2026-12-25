package main

import (
	"bufio"
	"context"
	"errors"
	"syscall"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/lifecycle"
	"github.com/shubhom/arcadeTTY/internal/process"
)

func TestShutdownWithActiveProcesses(t *testing.T) {
	app := lifecycle.New()
	manager := process.NewManager()

	t.Cleanup(func() {
		app.BeginShutdown()

		ctx, cancel := context.WithTimeout(
			context.Background(),
			5*time.Second,
		)
		defer cancel()

		if err := app.Wait(ctx); err != nil {
			t.Error(err)
		}
	})

	scripts := []struct {
		id     string
		script string
	}{
		{
			id:     "normal-game",
			script: "printf 'READY\\n'; exec sleep 60",
		},
		{
			id: "uncooperative-game",
			script: "trap '' TERM; printf 'READY\\n'; " +
				"while :; do sleep 1; done",
		},
	}

	processes := make([]*process.Process, 0, len(scripts))

	for _, script := range scripts {
		release, err := app.Acquire()
		if err != nil {
			t.Fatal(err)
		}

		p, err := manager.Start(
			app.Context(),
			process.Config{
				ID:          script.id,
				Binary:      "/bin/sh",
				Args:        []string{"-c", script.script},
				GracePeriod: 200 * time.Millisecond,
			},
		)
		if err != nil {
			release()
			t.Fatal(err)
		}

		processes = append(processes, p)

		go func(p *process.Process, release func()) {
			defer release()
			<-app.Context().Done()
			p.Close()
		}(p, release)

		ready := make(chan error, 1)

		go func(p *process.Process) {
			_, err := bufio.NewReader(p.PTY()).ReadString('\n')
			ready <- err
		}(p)

		select {
		case err := <-ready:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("process readiness timed out")
		}
	}

	if manager.Count() != 2 {
		t.Fatalf("expected 2 active processes")
	}

	started := time.Now()

	app.BeginShutdown()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	if err := app.Wait(ctx); err != nil {
		t.Fatal(err)
	}

	elapsed := time.Since(started)

	for _, p := range processes {
		info := p.Info()

		if info.State != process.StateExited {
			t.Errorf(
				"process %s did not exit: %s",
				info.ID,
				info.State,
			)
		}

		err := syscall.Kill(info.PID, 0)

		if !errors.Is(err, syscall.ESRCH) {
			t.Errorf(
				"expected process %d to be gone, got %v",
				info.PID,
				err,
			)
		}

		t.Logf(
			"process %s terminated: pid=%d exit=%d",
			info.ID,
			info.PID,
			info.ExitCode,
		)
	}

	if elapsed < 200*time.Millisecond {
		t.Error("forced termination grace period was not respected")
	}

	_, err := app.Acquire()

	if !errors.Is(err, lifecycle.ErrShuttingDown) {
		t.Fatalf("expected admission rejection, got %v", err)
	}

	t.Logf("shutdown completed in %s", elapsed)
}
