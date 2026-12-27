//go:build linux

package resources

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLinuxControllerRollbackOwnership(t *testing.T) {
	for _, stage := range []string{
		"partial-creation",
		"descriptor-failure",
		"cancelled-context",
	} {
		t.Run(stage, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "test-game")

			if err := os.Mkdir(path, 0755); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(
				context.Background(),
			)
			defer cancel()

			expectedErr := errors.New("startup failed")

			controller := &linuxController{
				gamesPath: root,
			}

			createGroup := func(
				context.Context,
				string,
				string,
				Limits,
			) (string, error) {
				if stage == "partial-creation" {
					return path, expectedErr
				}

				return path, nil
			}

			var opened *os.File

			openGroup := func(path string) (*os.File, error) {
				if stage == "partial-creation" {
					t.Fatal("unexpected descriptor allocation")
				}

				if stage == "descriptor-failure" {
					return nil, expectedErr
				}

				f, err := os.Open(path)
				if err != nil {
					return nil, err
				}

				opened = f

				cancel()

				return f, nil
			}

			group, err := controller.createWithOperations(
				ctx,
				"test-game",
				DefaultGameLimits(),
				createGroup,
				openGroup,
			)

			if group == nil {
				t.Fatal("failed rollback lost resource ownership")
			}

			t.Cleanup(func() {
				_ = os.Remove(path)
				_ = group.Close(context.Background())
			})

			if stage == "cancelled-context" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation error lost: %v", err)
				}
			} else if !errors.Is(err, expectedErr) {
				t.Fatalf("startup error lost: %v", err)
			}

			if err := group.Attach(
				exec.Command("/bin/true"),
			); err == nil {
				t.Fatal("failed resource group accepted attachment")
			}

			// Simulate external recovery of the failed
			// resource directory.
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}

			if err := group.Close(context.Background()); err != nil {
				t.Fatalf("resource recovery failed: %v", err)
			}

			if opened != nil {
				if _, err := opened.Stat(); !errors.Is(
					err,
					os.ErrClosed,
				) {
					t.Fatal("resource descriptor remains open")
				}
			}

			if err := group.Close(context.Background()); err != nil {
				t.Fatal("repeated cleanup failed")
			}
		})
	}
}
