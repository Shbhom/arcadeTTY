//go:build linux

package resources

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func discoverCgroupPath() (string, error) {
	var stat unix.Statfs_t

	if err := unix.Statfs(cgroupMountPath, &stat); err != nil {
		return "", fmt.Errorf(
			"inspect cgroup filesystem: %w", err,
		)
	}

	if stat.Type != unix.CGROUP2_SUPER_MAGIC {
		return "", fmt.Errorf(
			"%w: cgroup v2 filesystem required",
			ErrUnsupported,
		)
	}

	content, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", fmt.Errorf(
			"read process cgroup: %w", err,
		)
	}

	return parseCgroupPath(string(content))
}
