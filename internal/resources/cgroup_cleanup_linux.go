//go:build linux

package resources

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

const cgroupCleanupPollInterval = 10 * time.Millisecond

func killCgroup(groupPath string) error {
	err := writeCgroupFile(
		groupPath,
		"cgroup.kill",
		"1",
	)

	if errors.Is(err, os.ErrNotExist) {
		// A removed group requires no further termination.
		if _, statErr := os.Lstat(groupPath); errors.Is(
			statErr,
			os.ErrNotExist,
		) {
			return nil
		}
	}

	if err != nil {
		return fmt.Errorf(
			"kill cgroup %s: %w",
			groupPath,
			err,
		)
	}

	return nil
}

func waitCgroupEmpty(
	ctx context.Context,
	groupPath string,
) error {
	ticker := time.NewTicker(cgroupCleanupPollInterval)
	defer ticker.Stop()

	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf(
				"wait for empty cgroup: %w",
				err,
			)
		}

		content, err := readCgroupFile(
			groupPath,
			"cgroup.events",
		)

		if errors.Is(err, os.ErrNotExist) {
			if _, statErr := os.Lstat(groupPath); errors.Is(
				statErr,
				os.ErrNotExist,
			) {
				return nil
			}
		}

		if err != nil {
			return err
		}

		populated, err := parseCgroupPopulated(content)
		if err != nil {
			return err
		}

		if !populated {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf(
				"wait for empty cgroup: %w",
				ctx.Err(),
			)

		case <-ticker.C:
		}
	}
}

func removeCgroup(
	ctx context.Context,
	groupPath string,
) error {
	if err := waitCgroupEmpty(ctx, groupPath); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if err := os.Remove(groupPath); err != nil &&
		!errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf(
			"remove cgroup %s: %w",
			groupPath,
			err,
		)
	}

	return nil
}
