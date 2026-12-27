package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/resources"
)

// Supports returning partially allocated resources
// together with a controller creation error.
type startupFailureController struct {
	group resources.Group
	err   error
}

func (c *startupFailureController) Create(
	ctx context.Context,
	id string,
	limits resources.Limits,
) (resources.Group, error) {
	return c.group, c.err
}

type startupAttachmentGroup struct {
	*recordingResourceGroup

	attachErr   error
	attachCount int
}

func (g *startupAttachmentGroup) Attach(cmd *exec.Cmd) error {
	g.attachCount++

	if g.attachErr != nil {
		return g.attachErr
	}

	return g.recordingResourceGroup.Attach(cmd)
}

func TestManagerStartupRollback(t *testing.T) {
	createErr := errors.New("partial resource creation failed")
	attachErr := errors.New("resource attachment failed")
	rollbackErr := errors.New("startup rollback failed")

	tests := []struct {
		name          string
		createErr     error
		attachErr     error
		missingBinary bool
		expectedErr   error
		attachCount   int
	}{
		{
			name:        "partial-creation",
			createErr:   createErr,
			expectedErr: createErr,
		},
		{
			name:        "attachment-failure",
			attachErr:   attachErr,
			expectedErr: attachErr,
			attachCount: 1,
		},
		{
			name:          "executable-failure",
			missingBinary: true,
			expectedErr:   os.ErrNotExist,
			attachCount:   1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, failRollback := range []bool{false, true} {
				name := "successful-rollback"

				if failRollback {
					name = "failed-rollback"
				}

				t.Run(name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(
						context.Background(),
						5*time.Second,
					)
					defer cancel()

					recording := &recordingResourceGroup{}

					if failRollback {
						recording.closeErr = rollbackErr
					}

					group := &startupAttachmentGroup{
						recordingResourceGroup: recording,
						attachErr:              tt.attachErr,
					}

					controller := &startupFailureController{
						group: group,
						err:   tt.createErr,
					}

					m, err := NewManagerWithController(controller)
					if err != nil {
						t.Fatal(err)
					}

					cfg := Config{
						ID:     tt.name,
						Binary: "/bin/sh",
						Args:   []string{"-c", "exit 0"},
					}

					if tt.missingBinary {
						cfg.Binary = filepath.Join(
							t.TempDir(),
							"missing-game",
						)
					}

					t.Cleanup(func() {
						recording.closeErr = nil

						if _, exists := m.Get(cfg.ID); exists {
							_ = m.RetryCleanup(cfg.ID)
						}
					})

					p, err := m.Start(ctx, cfg)

					if p != nil {
						t.Fatal("failed startup returned a running process")
					}

					if !errors.Is(err, tt.expectedErr) {
						t.Fatalf("unexpected startup error: %v", err)
					}

					if group.attachCount != tt.attachCount {
						t.Fatalf(
							"unexpected attachment count: %d",
							group.attachCount,
						)
					}

					if recording.closeCalls != 1 {
						t.Fatal("startup rollback was not attempted once")
					}

					if !failRollback {
						if m.Count() != 0 {
							t.Fatal("successful rollback retained resources")
						}

						return
					}

					if !errors.Is(err, rollbackErr) {
						t.Fatal("rollback error was lost")
					}

					if m.Count() != 1 {
						t.Fatal("failed rollback lost manager ownership")
					}

					retained, exists := m.Get(cfg.ID)
					if !exists {
						t.Fatal("failed startup is not registered")
					}

					info := retained.Info()

					if info.State != StateFailed {
						t.Fatalf("unexpected process state: %s", info.State)
					}

					if info.CleanupState != CleanupFailed {
						t.Fatal("cleanup failure was not recorded")
					}

					if info.PID != 0 {
						t.Fatal("failed startup reported an OS process")
					}

					select {
					case <-retained.Done():
					default:
						t.Fatal("process completion not published")
					}

					select {
					case <-retained.CleanupDone():
					default:
						t.Fatal("rollback completion not published")
					}

					select {
					case <-retained.CleanupSucceeded():
						t.Fatal("failed rollback reported success")
					default:
					}

					// The unresolved resource group must
					// prevent reuse of the process ID.
					if _, err := m.Start(ctx, cfg); !errors.Is(
						err,
						ErrProcessExists,
					) {
						t.Fatalf("unexpected duplicate ID result: %v", err)
					}

					// Recovery must remain possible.
					recording.closeErr = nil

					if err := m.RetryCleanup(cfg.ID); err != nil {
						t.Fatal(err)
					}

					if m.Count() != 0 {
						t.Fatal("recovered startup remains registered")
					}

					if recording.closeCalls != 2 {
						t.Fatal("unexpected rollback attempt count")
					}
				})
			}
		})
	}
}

func TestManagerStartTrackedRetainedOwnership(t *testing.T) {
	attachErr := errors.New("attachment failed")
	rollbackErr := errors.New("rollback failed")

	group := &recordingResourceGroup{
		attachErr: attachErr,
		closeErr:  rollbackErr,
	}

	m, err := NewManagerWithController(
		&recordingResourceController{
			group: group,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	p, err := m.StartTracked(
		context.Background(),
		Config{
			ID:     "tracked-startup",
			Binary: "/bin/sh",
		},
	)

	if p == nil {
		t.Fatal("retained startup ownership was lost")
	}

	t.Cleanup(func() {
		group.closeErr = nil
		_ = p.RetryCleanup()
	})

	if !errors.Is(err, attachErr) ||
		!errors.Is(err, rollbackErr) {
		t.Fatalf("startup errors were lost: %v", err)
	}

	registered, exists := m.Get("tracked-startup")

	if !exists || registered != p {
		t.Fatal("returned process is not the registered owner")
	}

	group.closeErr = nil

	if err := m.RetryCleanup("tracked-startup"); err != nil {
		t.Fatal(err)
	}

	if m.Count() != 0 {
		t.Fatal("recovered startup remains registered")
	}
}
