package resources

import (
	"fmt"
	"path"
	"strconv"
	"strings"
)

const requiredControllers = "cpu memory pids"

func validateCgroupRoot(actual, expected string) error {
	if expected == "" {
		return fmt.Errorf("ARCADE_CGROUP_ROOT is required")
	}

	if path.Clean(expected) != expected {
		return fmt.Errorf("invalid configured cgroup root")
	}

	if !strings.HasPrefix(expected, cgroupMountPath+"/") {
		return fmt.Errorf("cgroup root must be below %s", cgroupMountPath)
	}

	if actual != expected {
		return fmt.Errorf(
			"unexpected cgroup root: got %q, expected %q",
			actual,
			expected,
		)
	}

	return nil
}

func validateControllers(content string) error {
	available := make(map[string]bool)

	for _, controller := range strings.Fields(content) {
		available[controller] = true
	}

	for _, controller := range strings.Fields(requiredControllers) {
		if !available[controller] {
			return fmt.Errorf(
				"required cgroup controller unavailable: %s",
				controller,
			)
		}
	}

	return nil
}

func validateExclusiveProcess(content string, pid int) error {
	if pid <= 0 {
		return fmt.Errorf("invalid process PID")
	}

	processes := strings.Fields(content)

	if len(processes) != 1 ||
		processes[0] != strconv.Itoa(pid) {
		return fmt.Errorf(
			"cgroup must exclusively contain process %d",
			pid,
		)
	}

	return nil
}
