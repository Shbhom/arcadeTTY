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
	// Create allocates a resource group.
	//
	// On success, it returns a non-nil Group and nil error.
	//
	// On failure, it returns nil if all allocated resources
	// were successfully rolled back.
	//
	// If rollback fails, it returns a non-nil Group together
	// with an error, transferring ownership of the remaining
	// resources to the caller for cleanup.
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
