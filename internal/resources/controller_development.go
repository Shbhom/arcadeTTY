package resources

import (
	"context"
	"fmt"
	"os/exec"
)

type developmentController struct{}

type developmentGroup struct{}

// Compile-time interface checks.
var (
	_ Controller = (*developmentController)(nil)
	_ Group      = (*developmentGroup)(nil)
)

func NewDevelopmentController() Controller {
	return &developmentController{}
}

func (c *developmentController) Create(
	ctx context.Context,
	id string,
	limits Limits,
) (Group, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := ValidateGroupID(id); err != nil {
		return nil, err
	}

	if err := limits.Validate(); err != nil {
		return nil, fmt.Errorf(
			"invalid resource limits: %w", err,
		)
	}

	return &developmentGroup{}, nil
}

func (g *developmentGroup) Attach(cmd *exec.Cmd) error {
	if cmd == nil {
		return fmt.Errorf("command is required")
	}

	if cmd.Process != nil {
		return fmt.Errorf("command has already started")
	}

	return nil
}

func (g *developmentGroup) Kill() error {
	return nil
}

func (g *developmentGroup) Close(ctx context.Context) error {
	return nil
}
