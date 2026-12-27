package sandbox

import "errors"

var ErrUnsupported = errors.New(
	"game sandboxing is unsupported",
)

// Launcher prepares a game execution command.
//
// It does not start processes, allocate resource groups,
// manage terminals or own game workspaces.
type Launcher interface {
	Build(cfg Config) (Command, error)
}
