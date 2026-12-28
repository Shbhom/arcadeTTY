package arcade

import (
	"context"
	"fmt"

	"github.com/shubhom/arcadeTTY/internal/process"
)

// Only a successful, uncanceled execution is eligible to submit a score.
// Process and workspace cleanup must also succeed before the TUI saves it.
func validateGameResult(ctx context.Context, result process.Result) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if result.Err != nil {
		return result.Err
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("game exited with status %d", result.ExitCode)
	}
	return nil
}
