package resources

import (
	"fmt"
	"path"
	"strings"
)

const cgroupMountPath = "/sys/fs/cgroup"

// parseCgroupPath extracts the unified cgroup v2
// path from the contents of /proc/self/cgroup.
func parseCgroupPath(content string) (string, error) {
	var result string

	for _, line := range strings.Split(content, "\n") {
		parts := strings.SplitN(line, ":", 3)

		if len(parts) != 3 {
			continue
		}

		if parts[0] != "0" || parts[1] != "" {
			continue
		}

		group := parts[2]

		if !path.IsAbs(group) {
			return "", fmt.Errorf(
				"cgroup path must be absolute: %q", group,
			)
		}

		if path.Clean(group) != group ||
			strings.ContainsRune(group, '\x00') {
			return "", fmt.Errorf(
				"invalid cgroup path: %q", group,
			)
		}

		if group == "/" {
			return "", fmt.Errorf(
				"refusing to manage the root cgroup",
			)
		}

		if result != "" {
			return "", fmt.Errorf(
				"multiple unified cgroup entries",
			)
		}

		result = path.Join(cgroupMountPath, group)
	}

	if result == "" {
		return "", fmt.Errorf(
			"unified cgroup v2 entry not found",
		)
	}

	return result, nil
}
