//go:build linux

package resources

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func openCgroupDirectory(groupPath string) (*os.File, error) {
	fd, err := unix.Open(
		groupPath,
		unix.O_RDONLY|
			unix.O_DIRECTORY|
			unix.O_CLOEXEC|
			unix.O_NOFOLLOW,
		0,
	)

	if err != nil {
		return nil, fmt.Errorf(
			"open cgroup directory: %w",
			err,
		)
	}

	file := os.NewFile(uintptr(fd), groupPath)

	var stat unix.Statfs_t

	if err := unix.Fstatfs(fd, &stat); err != nil {
		_ = file.Close()

		return nil, fmt.Errorf(
			"inspect cgroup filesystem: %w",
			err,
		)
	}

	if stat.Type != unix.CGROUP2_SUPER_MAGIC {
		_ = file.Close()

		return nil, fmt.Errorf(
			"%s is not a cgroup v2 directory",
			groupPath,
		)
	}

	return file, nil
}

func configureCgroupPlacement(
	cmd *exec.Cmd,
	group *os.File,
) error {
	if cmd == nil {
		return fmt.Errorf("command must not be nil")
	}

	if cmd.Process != nil {
		return fmt.Errorf("command has already started")
	}

	if group == nil {
		return fmt.Errorf("cgroup descriptor must not be nil")
	}

	fd := group.Fd()

	if fd == ^uintptr(0) {
		return fmt.Errorf("cgroup descriptor is closed")
	}

	attrs := syscall.SysProcAttr{}

	if cmd.SysProcAttr != nil {
		attrs = *cmd.SysProcAttr
	}

	if attrs.UseCgroupFD {
		return fmt.Errorf(
			"command already has cgroup placement configured",
		)
	}

	attrs.UseCgroupFD = true
	attrs.CgroupFD = int(fd)

	cmd.SysProcAttr = &attrs

	return nil
}
