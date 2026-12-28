package lifecycle

import "errors"

// ErrGameExecutionTimeout identifies expiry of the game's own execution
// deadline, rather than cancellation of its parent SSH session.
var ErrGameExecutionTimeout = errors.New("game execution time limit reached")
