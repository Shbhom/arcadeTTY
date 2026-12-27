//go:build linux

package resources

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func createGameCgroup(
	ctx context.Context,
	gamesPath string,
	id string,
	limits Limits,
) (string, error) {
	return createGameCgroupWithLimits(
		ctx,
		gamesPath,
		id,
		limits,
		applyGameLimits,
	)
}

func createGameCgroupWithLimits(
	ctx context.Context,
	gamesPath string,
	id string,
	limits Limits,
	applyLimits func(string, Limits) error,
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	if err := ValidateGroupID(id); err != nil {
		return "", err
	}

	if err := limits.Validate(); err != nil {
		return "", fmt.Errorf(
			"invalid game limits: %w", err,
		)
	}

	groupPath := filepath.Join(gamesPath, id)

	if err := os.Mkdir(groupPath, 0755); err != nil {
		return "", fmt.Errorf(
			"create game cgroup %s: %w",
			id,
			err,
		)
	}

	rollback := func(cause error) (string, error) {
		if err := os.Remove(groupPath); err != nil &&
			!errors.Is(err, os.ErrNotExist) {
			// Rollback failed. Preserve the path so
			// ownership can be transferred to the caller.
			return groupPath, errors.Join(
				cause,
				fmt.Errorf(
					"rollback game cgroup %s: %w",
					id,
					err,
				),
			)
		}

		return "", cause
	}

	if err := applyLimits(groupPath, limits); err != nil {
		return rollback(err)
	}

	if err := ctx.Err(); err != nil {
		return rollback(err)
	}

	return groupPath, nil
}
