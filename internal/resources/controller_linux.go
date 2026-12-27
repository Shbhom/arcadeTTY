//go:build linux

package resources

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

type linuxController struct {
	gamesPath string
}

var _ Controller = (*linuxController)(nil)

func newProductionController() (Controller, error) {
	gamesPath, err := initializeHierarchy()
	if err != nil {
		return nil, fmt.Errorf(
			"initialize production resource controller: %w",
			err,
		)
	}

	return &linuxController{
		gamesPath: gamesPath,
	}, nil
}

func (c *linuxController) Create(
	ctx context.Context,
	id string,
	limits Limits,
) (Group, error) {
	return c.createWithOperations(
		ctx,
		id,
		limits,
		createGameCgroup,
		openCgroupDirectory,
	)
}

func (c *linuxController) createWithOperations(
	ctx context.Context,
	id string,
	limits Limits,
	createGroup func(
		context.Context,
		string,
		string,
		Limits,
	) (string, error),
	openGroup func(string) (*os.File, error),
) (Group, error) {
	groupPath, err := createGroup(
		ctx,
		c.gamesPath,
		id,
		limits,
	)

	if groupPath == "" {
		if err == nil {
			return nil, errors.New(
				"resource creation returned an empty path",
			)
		}

		return nil, err
	}

	// Establish ownership immediately.
	group := &linuxGroup{
		path: groupPath,
	}

	if err != nil {
		// Initial rollback failed. Transfer ownership
		// of the unresolved cgroup to the caller.
		group.closing = true

		return group, err
	}

	descriptor, err := openGroup(groupPath)

	group.descriptor = descriptor

	if err != nil {
		return rollbackLinuxGroup(group, err)
	}

	if descriptor == nil {
		return rollbackLinuxGroup(
			group,
			errors.New("resource group descriptor is nil"),
		)
	}

	if err := ctx.Err(); err != nil {
		return rollbackLinuxGroup(group, err)
	}

	return group, nil
}

func rollbackLinuxGroup(
	group *linuxGroup,
	cause error,
) (Group, error) {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	if err := group.Close(ctx); err != nil {
		return group, errors.Join(
			cause,
			fmt.Errorf(
				"rollback resource group: %w",
				err,
			),
		)
	}

	return nil, cause
}
