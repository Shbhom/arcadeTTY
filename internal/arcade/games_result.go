package arcade

import (
	"context"
	"errors"
	"fmt"

	"github.com/shubhom/arcadeTTY/internal/gamestart"
	"github.com/shubhom/arcadeTTY/internal/process"
)

// Only a successful, uncanceled execution is eligible to submit a score.
// Process and workspace cleanup must also succeed before the TUI saves it.
func validateGameResult(ctx context.Context, result process.Result) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Bubblewrap and the development launcher propagate the game's
	// exit status. Handle the reserved start-screen status before the
	// generic exec.ExitError, while still preserving its error details.
	if result.ExitCode == gamestart.ExpiredExitCode {
		return errors.Join(gamestart.ErrStartTimeout, result.Err)
	}
	if result.Err != nil {
		return result.Err
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("game exited with status %d", result.ExitCode)
	}
	return nil
}
