//go:build linux

package resources

import (
	"context"
	"errors"
	"fmt"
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
	groupPath, err := createGameCgroup(
		ctx,
		c.gamesPath,
		id,
		limits,
	)
	if err != nil {
		return nil, err
	}

	descriptor, err := openCgroupDirectory(groupPath)
	if err != nil {
		return nil, errors.Join(
			err,
			rollbackCreatedCgroup(groupPath),
		)
	}

	if err := ctx.Err(); err != nil {
		return nil, errors.Join(
			err,
			descriptor.Close(),
			rollbackCreatedCgroup(groupPath),
		)
	}

	return &linuxGroup{
		path:       groupPath,
		descriptor: descriptor,
	}, nil
}

func rollbackCreatedCgroup(groupPath string) error {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		3*time.Second,
	)
	defer cancel()

	return removeCgroup(ctx, groupPath)
}
