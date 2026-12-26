//go:build linux

package resources

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

func initializeHierarchy() (string, error) {
	root, err := discoverCgroupPath()
	if err != nil {
		return "", err
	}

	if err := validateCgroupRoot(
		root,
		os.Getenv("ARCADE_CGROUP_ROOT"),
	); err != nil {
		return "", err
	}

	if os.Geteuid() == 0 {
		return "", fmt.Errorf(
			"production resource controller must not run as root",
		)
	}

	controllers, err := readCgroupFile(
		root,
		"cgroup.controllers",
	)
	if err != nil {
		return "", err
	}

	if err := validateControllers(controllers); err != nil {
		return "", err
	}

	processes, err := readCgroupFile(root, "cgroup.procs")
	if err != nil {
		return "", err
	}

	if err := validateExclusiveProcess(
		processes,
		os.Getpid(),
	); err != nil {
		return "", err
	}

	if err := verifyAggregateLimits(
		root,
		DefaultServerLimits(),
	); err != nil {
		return "", err
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		return "", fmt.Errorf(
			"inspect cgroup root: %w", err,
		)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			return "", fmt.Errorf(
				"unexpected existing child cgroup: %s",
				entry.Name(),
			)
		}
	}

	serverPath := filepath.Join(root, "server")
	gamesPath := filepath.Join(root, "games")

	if err := os.Mkdir(serverPath, 0755); err != nil {
		return "", fmt.Errorf(
			"create server cgroup: %w", err,
		)
	}

	if err := os.Mkdir(gamesPath, 0755); err != nil {
		return "", fmt.Errorf(
			"create games cgroup: %w", err,
		)
	}

	if err := writeCgroupFile(
		serverPath,
		"cgroup.procs",
		strconv.Itoa(os.Getpid()),
	); err != nil {
		return "", err
	}

	const enableControllers = "+cpu +memory +pids"

	if err := writeCgroupFile(
		root,
		"cgroup.subtree_control",
		enableControllers,
	); err != nil {
		return "", err
	}

	if err := writeCgroupFile(
		gamesPath,
		"cgroup.subtree_control",
		enableControllers,
	); err != nil {
		return "", err
	}

	return gamesPath, nil
}
