//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

type productionLauncher struct{}

var _ Launcher = (*productionLauncher)(nil)

func newProductionLauncher() (Launcher, error) {
	if os.Getuid() == 0 || os.Geteuid() == 0 {
		return nil, fmt.Errorf(
			"production sandbox launcher must not run as root",
		)
	}

	if err := validateBubblewrapInstallation(); err != nil {
		return nil, err
	}

	return &productionLauncher{}, nil
}

func (l *productionLauncher) Build(
	cfg Config,
) (Command, error) {
	// Revalidate the trusted launcher before
	// constructing a new game command.
	if err := validateBubblewrapInstallation(); err != nil {
		return Command{}, err
	}

	return BuildLinuxCommand(cfg)
}

func validateBubblewrapInstallation() error {
	current := filepath.Dir(BubblewrapPath)

	for {
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf(
				"inspect Bubblewrap directory %s: %w",
				current,
				err,
			)
		}

		if err := validateBubblewrapDirectory(
			info,
			current,
		); err != nil {
			return err
		}

		parent := filepath.Dir(current)

		if parent == current {
			break
		}

		current = parent
	}

	info, err := os.Lstat(BubblewrapPath)
	if err != nil {
		return fmt.Errorf(
			"inspect Bubblewrap executable: %w",
			err,
		)
	}

	if err := validateBubblewrapExecutable(info); err != nil {
		return err
	}

	_, err = unix.Getxattr(
		BubblewrapPath,
		"security.capability",
		nil,
	)

	if err := validateBubblewrapCapabilities(err); err != nil {
		return err
	}

	if err := unix.Access(
		BubblewrapPath,
		unix.X_OK,
	); err != nil {
		return fmt.Errorf(
			"Bubblewrap is not accessible for execution: %w",
			err,
		)
	}

	return nil
}

func validateBubblewrapDirectory(
	info os.FileInfo,
	path string,
) error {
	if !info.IsDir() {
		return fmt.Errorf(
			"Bubblewrap parent is not a directory: %s",
			path,
		)
	}

	return validateRootOwnership(info, path)
}

func validateBubblewrapExecutable(
	info os.FileInfo,
) error {
	if !info.Mode().IsRegular() {
		return fmt.Errorf(
			"Bubblewrap must be a regular executable file",
		)
	}

	if info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf(
			"Bubblewrap is not executable",
		)
	}

	if info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return fmt.Errorf(
			"privileged Bubblewrap executable is not allowed",
		)
	}

	return validateRootOwnership(
		info,
		BubblewrapPath,
	)
}

func validateBubblewrapCapabilities(err error) error {
	switch {
	case err == nil:
		return fmt.Errorf(
			"Bubblewrap executable capabilities are not allowed",
		)

	case errors.Is(err, unix.ENODATA):
		return nil

	case errors.Is(err, unix.ENOTSUP):
		return nil

	default:
		return fmt.Errorf(
			"inspect Bubblewrap executable capabilities: %w",
			err,
		)
	}
}

func validateRootOwnership(
	info os.FileInfo,
	path string,
) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf(
			"cannot determine ownership: %s",
			path,
		)
	}

	if stat.Uid != 0 {
		return fmt.Errorf(
			"sandbox path must be root-owned: %s",
			path,
		)
	}

	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf(
			"sandbox path is group or world writable: %s",
			path,
		)
	}

	return nil
}
