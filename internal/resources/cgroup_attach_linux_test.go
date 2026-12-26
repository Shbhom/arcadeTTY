//go:build linux

package resources

import (
	"os"
	"os/exec"
	"syscall"
	"testing"
)

func TestOpenCgroupDirectoryRejectsRegularFilesystem(t *testing.T) {
	file, err := openCgroupDirectory(t.TempDir())

	if err == nil {
		_ = file.Close()
		t.Fatal("expected non-cgroup filesystem rejection")
	}
}

func TestConfigureCgroupPlacement(t *testing.T) {
	file, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	cmd := exec.Command("/bin/true")

	if err := configureCgroupPlacement(cmd, file); err != nil {
		t.Fatal(err)
	}

	if cmd.SysProcAttr == nil {
		t.Fatal("missing process attributes")
	}

	if !cmd.SysProcAttr.UseCgroupFD {
		t.Fatal("atomic cgroup placement not enabled")
	}

	if cmd.SysProcAttr.CgroupFD != int(file.Fd()) {
		t.Fatal("unexpected cgroup descriptor")
	}
}

func TestConfigureCgroupPlacementPreservesAttributes(t *testing.T) {
	file, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	original := &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}

	cmd := exec.Command("/bin/true")
	cmd.SysProcAttr = original

	if err := configureCgroupPlacement(cmd, file); err != nil {
		t.Fatal(err)
	}

	if !cmd.SysProcAttr.Setsid ||
		!cmd.SysProcAttr.Setctty ||
		cmd.SysProcAttr.Ctty != 0 {
		t.Fatal("existing process attributes were lost")
	}

	if original.UseCgroupFD {
		t.Fatal("original attributes were modified")
	}

	if !cmd.SysProcAttr.UseCgroupFD {
		t.Fatal("cgroup placement not configured")
	}
}

func TestConfigureCgroupPlacementInvalidInputs(t *testing.T) {
	file, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	t.Run("nil command", func(t *testing.T) {
		if err := configureCgroupPlacement(nil, file); err == nil {
			t.Fatal("expected nil command rejection")
		}
	})

	t.Run("nil descriptor", func(t *testing.T) {
		cmd := exec.Command("/bin/true")

		if err := configureCgroupPlacement(cmd, nil); err == nil {
			t.Fatal("expected nil descriptor rejection")
		}
	})

	t.Run("closed descriptor", func(t *testing.T) {
		closed, err := os.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}

		if err := closed.Close(); err != nil {
			t.Fatal(err)
		}

		cmd := exec.Command("/bin/true")

		if err := configureCgroupPlacement(cmd, closed); err == nil {
			t.Fatal("expected closed descriptor rejection")
		}
	})

	t.Run("already configured", func(t *testing.T) {
		cmd := exec.Command("/bin/true")

		if err := configureCgroupPlacement(cmd, file); err != nil {
			t.Fatal(err)
		}

		if err := configureCgroupPlacement(cmd, file); err == nil {
			t.Fatal("expected duplicate configuration rejection")
		}
	})

	t.Run("already started", func(t *testing.T) {
		cmd := exec.Command("/bin/true")

		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}

		if err := configureCgroupPlacement(cmd, file); err == nil {
			t.Fatal("expected started command rejection")
		}
	})
}
