package arcade

import (
	"context"
	"errors"
	"testing"

	"github.com/shubhom/arcadeTTY/internal/process"
)

func TestGameResultScoreEligibility(t *testing.T) {
	ctx := context.Background()
	failure := errors.New("game failed")
	canceled, cancel := context.WithCancel(ctx)
	cancel()

	for _, tc := range []struct {
		name    string
		ctx     context.Context
		result  process.Result
		wantErr bool
	}{
		{"success", ctx, process.Result{ExitCode: 0}, false},
		{"nonzero", ctx, process.Result{ExitCode: 1}, true},
		{"process error", ctx, process.Result{Err: failure}, true},
		{"canceled", canceled, process.Result{ExitCode: 0}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateGameResult(tc.ctx, tc.result)
			if (err != nil) != tc.wantErr {
				t.Fatalf("got %v, want error = %v", err, tc.wantErr)
			}
		})
	}
}
