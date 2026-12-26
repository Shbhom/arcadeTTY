package resources

import (
	"context"
	"errors"
	"os/exec"
)

var (
	ErrUnsupported = errors.New(
		"resource enforcement is unsupported",
	)

	ErrInvalidGroupID = errors.New(
		"invalid resource group ID",
	)
)

// Controller creates isolated resource groups.
type Controller interface {
	Create(
		ctx context.Context,
		id string,
		limits Limits,
	) (Group, error)
}

// Group represents the resource boundary of
// an individual game instance.
type Group interface {
	// Attach configures an unstarted command to
	// execute inside this resource group.
	Attach(cmd *exec.Cmd) error

	// Kill terminates all processes in the group,
	// including descendants.
	Kill() error

	// Close releases resources and removes the group.
	// It must be safe to call repeatedly.
	Close(ctx context.Context) error
}
