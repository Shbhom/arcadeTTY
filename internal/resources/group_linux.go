//go:build linux

package resources

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
)

type linuxGroup struct {
	mu sync.Mutex

	path       string
	descriptor *os.File

	attached bool
	closing  bool
	closed   bool
}

var _ Group = (*linuxGroup)(nil)

func (g *linuxGroup) Attach(cmd *exec.Cmd) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.closing || g.closed {
		return fmt.Errorf("resource group is closing or closed")
	}

	if g.attached {
		return fmt.Errorf(
			"resource group already has a configured command",
		)
	}

	if err := configureCgroupPlacement(
		cmd,
		g.descriptor,
	); err != nil {
		return err
	}

	g.attached = true

	return nil
}

func (g *linuxGroup) Kill() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.closed {
		return nil
	}

	g.closing = true

	return killCgroup(g.path)
}

func (g *linuxGroup) Close(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.closed {
		return nil
	}

	g.closing = true

	// Terminate any remaining game processes.
	if err := killCgroup(g.path); err != nil {
		return err
	}

	// Wait for termination and remove the cgroup.
	if err := removeCgroup(ctx, g.path); err != nil {
		return err
	}

	var closeErr error

	if g.descriptor != nil {
		closeErr = g.descriptor.Close()
		g.descriptor = nil
	}

	g.closed = true

	if closeErr != nil &&
		!errors.Is(closeErr, os.ErrClosed) {
		return fmt.Errorf(
			"close cgroup descriptor: %w",
			closeErr,
		)
	}

	return nil
}
