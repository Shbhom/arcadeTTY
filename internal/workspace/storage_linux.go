//go:build linux

package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func validateProductionStorage(path string) error {
	if os.Geteuid() == 0 {
		return fmt.Errorf(
			"production workspace must not run as root",
		)
	}

	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf(
			"inspect workspace root: %w",
			err,
		)
	}

	if !info.IsDir() {
		return fmt.Errorf(
			"workspace root must be a directory",
		)
	}

	if info.Mode().Perm() != 0o700 {
		return fmt.Errorf(
			"workspace root must have permissions 0700",
		)
	}

	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf(
			"cannot determine workspace ownership",
		)
	}

	if owner.Uid != uint32(os.Geteuid()) ||
		owner.Gid != uint32(os.Getegid()) {
		return fmt.Errorf(
			"workspace root ownership does not match service",
		)
	}

	parent, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf(
			"inspect workspace parent: %w",
			err,
		)
	}

	parentStat, ok := parent.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf(
			"cannot inspect workspace parent filesystem",
		)
	}

	// Require a separate filesystem rather than an
	// ordinary directory on the surrounding filesystem.
	if owner.Dev == parentStat.Dev {
		return fmt.Errorf(
			"workspace root requires a dedicated filesystem",
		)
	}

	var stat unix.Statfs_t

	if err := unix.Statfs(path, &stat); err != nil {
		return fmt.Errorf(
			"inspect workspace filesystem: %w",
			err,
		)
	}

	return validateStorageFilesystem(stat)
}

func validateStorageFilesystem(stat unix.Statfs_t) error {
	if stat.Type != unix.TMPFS_MAGIC {
		return fmt.Errorf(
			"workspace filesystem must be tmpfs",
		)
	}

	const requiredFlags = unix.ST_NOSUID |
		unix.ST_NODEV |
		unix.ST_NOEXEC

	if stat.Flags&requiredFlags != requiredFlags {
		return fmt.Errorf(
			"workspace requires nosuid,nodev,noexec",
		)
	}

	if stat.Flags&unix.ST_RDONLY != 0 {
		return fmt.Errorf(
			"workspace filesystem is read-only",
		)
	}

	// Use division to avoid integer overflow when
	// validating the reported filesystem capacity.
	if stat.Frsize <= 0 ||
		stat.Blocks == 0 ||
		stat.Blocks > uint64(maxStorageBytes)/
			uint64(stat.Frsize) {
		return fmt.Errorf(
			"workspace capacity must be bounded to 128 MiB",
		)
	}

	if stat.Files == 0 ||
		stat.Files > maxStorageInodes {
		return fmt.Errorf(
			"workspace inode limit must not exceed %d",
			maxStorageInodes,
		)
	}

	return nil
}
