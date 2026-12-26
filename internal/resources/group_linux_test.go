//go:build linux

package resources

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func newTestLinuxGroup(t *testing.T) *linuxGroup {
	t.Helper()

	root := t.TempDir()

	groupPath := filepath.Join(root, "game")

	if err := os.Mkdir(groupPath, 0755); err != nil {
		t.Fatal(err)
	}

	descriptor, err := os.Open(groupPath)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = descriptor.Close()
	})

	return &linuxGroup{
		path:       groupPath,
		descriptor: descriptor,
	}
}

func TestLinuxGroupAttach(t *testing.T) {
	group := newTestLinuxGroup(t)

	cmd := exec.Command("/bin/true")

	if err := group.Attach(cmd); err != nil {
		t.Fatal(err)
	}

	if cmd.SysProcAttr == nil ||
		!cmd.SysProcAttr.UseCgroupFD {
		t.Fatal("atomic placement was not configured")
	}

	if !group.attached {
		t.Fatal("group attachment state not updated")
	}
}

func TestLinuxGroupDuplicateAttach(t *testing.T) {
	group := newTestLinuxGroup(t)

	if err := group.Attach(
		exec.Command("/bin/true"),
	); err != nil {
		t.Fatal(err)
	}

	if err := group.Attach(
		exec.Command("/bin/true"),
	); err == nil {
		t.Fatal("expected duplicate attachment rejection")
	}
}

func TestLinuxGroupInvalidAttach(t *testing.T) {
	group := newTestLinuxGroup(t)

	if err := group.Attach(nil); err == nil {
		t.Fatal("expected nil command rejection")
	}

	if group.attached {
		t.Fatal("failed attachment changed group state")
	}

	if err := group.Attach(
		exec.Command("/bin/true"),
	); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxGroupAttachAfterKill(t *testing.T) {
	group := newTestLinuxGroup(t)

	// Simulate an already removed cgroup.
	if err := os.Remove(group.path); err != nil {
		t.Fatal(err)
	}

	if err := group.Kill(); err != nil {
		t.Fatal(err)
	}

	if err := group.Attach(
		exec.Command("/bin/true"),
	); err == nil {
		t.Fatal("expected attachment rejection")
	}
}

func TestLinuxGroupRepeatedClose(t *testing.T) {
	group := newTestLinuxGroup(t)

	if err := os.Remove(group.path); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 10; i++ {
		if err := group.Close(
			context.Background(),
		); err != nil {
			t.Fatal(err)
		}

		if err := group.Kill(); err != nil {
			t.Fatal(err)
		}
	}

	if !group.closed {
		t.Fatal("group was not marked closed")
	}

	if group.descriptor != nil {
		t.Fatal("descriptor was not released")
	}

	if err := group.Attach(
		exec.Command("/bin/true"),
	); err == nil {
		t.Fatal("expected closed group rejection")
	}
}

func TestLinuxGroupCloseRetry(t *testing.T) {
	group := newTestLinuxGroup(t)

	// Ordinary directories lack cgroup.kill,
	// so the initial cleanup must fail.
	if err := group.Close(
		context.Background(),
	); err == nil {
		t.Fatal("expected cleanup failure")
	}

	if group.closed {
		t.Fatal("failed cleanup marked group closed")
	}

	if group.descriptor == nil {
		t.Fatal("descriptor released prematurely")
	}

	if err := group.Attach(
		exec.Command("/bin/true"),
	); err == nil {
		t.Fatal("closing group accepted attachment")
	}

	// Simulate the group being removed externally.
	if err := os.Remove(group.path); err != nil {
		t.Fatal(err)
	}

	if err := group.Close(
		context.Background(),
	); err != nil {
		t.Fatal(err)
	}

	if !group.closed {
		t.Fatal("cleanup retry did not close group")
	}
}
