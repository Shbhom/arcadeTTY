package process

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/resources"
)

type recordingResourceController struct {
	group     resources.Group
	createErr error

	createCalls int
	id          string
	limits      resources.Limits
}

func (c *recordingResourceController) Create(
	ctx context.Context,
	id string,
	limits resources.Limits,
) (resources.Group, error) {
	c.createCalls++
	c.id = id
	c.limits = limits

	if c.createErr != nil {
		return nil, c.createErr
	}

	return c.group, nil
}

type recordingResourceGroup struct {
	attachCalls int
	closeCalls  int

	attachedCommand *exec.Cmd
	attachedStarted bool

	attachErr error
	closeErr  error
}

func (g *recordingResourceGroup) Attach(
	cmd *exec.Cmd,
) error {
	g.attachCalls++
	g.attachedCommand = cmd
	g.attachedStarted = cmd.Process != nil

	return g.attachErr
}

func (g *recordingResourceGroup) Kill() error {
	return nil
}

func (g *recordingResourceGroup) Close(
	ctx context.Context,
) error {
	g.closeCalls++
	return g.closeErr
}

var _ resources.Controller = (*recordingResourceController)(nil)
var _ resources.Group = (*recordingResourceGroup)(nil)

func TestProcessResourcePlacement(t *testing.T) {
	group := &recordingResourceGroup{}

	controller := &recordingResourceController{
		group: group,
	}

	manager, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := manager.Start(ctx, Config{
		ID:     "resource-test",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}

		// Temporary explicit resource cleanup until
		// Process.Close integration in Step 5.5.5.
		if err := closeStartupResourceGroup(group); err != nil {
			t.Error(err)
		}
	})

	result, err := p.WaitContext(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if result.Err != nil {
		t.Fatal(result.Err)
	}

	if controller.createCalls != 1 {
		t.Fatal("expected exactly one resource group creation")
	}

	if controller.id != "resource-test" {
		t.Fatalf("unexpected resource ID: %s", controller.id)
	}

	if controller.limits != resources.DefaultGameLimits() {
		t.Fatal("unexpected resource limits")
	}

	if group.attachCalls != 1 {
		t.Fatal("expected exactly one attachment")
	}

	if group.attachedStarted {
		t.Fatal("command was started before resource attachment")
	}

	if group.attachedCommand != p.cmd {
		t.Fatal("incorrect command attached")
	}

	if p.resourceGroup != group {
		t.Fatal("process did not retain its resource group")
	}
}

func TestProcessResourceCreationFailure(t *testing.T) {
	expectedErr := errors.New("resource creation failed")

	controller := &recordingResourceController{
		createErr: expectedErr,
	}

	manager, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	p, err := manager.Start(
		context.Background(),
		Config{
			ID:     "resource-test",
			Binary: "/bin/true",
		},
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("unexpected error: %v", err)
	}

	if p != nil {
		t.Fatal("failed resource creation returned a process")
	}

	if manager.Count() != 0 {
		t.Fatal("failed process was registered")
	}
}

func TestProcessResourceAttachmentFailure(t *testing.T) {
	expectedErr := errors.New("resource attachment failed")

	group := &recordingResourceGroup{
		attachErr: expectedErr,
	}

	controller := &recordingResourceController{
		group: group,
	}

	manager, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	p, err := manager.Start(
		context.Background(),
		Config{
			ID:     "resource-test",
			Binary: "/bin/true",
		},
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("unexpected error: %v", err)
	}

	if p != nil {
		t.Fatal("failed attachment returned a process")
	}

	if group.closeCalls != 1 {
		t.Fatal("resource group was not rolled back")
	}

	if group.attachedCommand.Process != nil {
		t.Fatal("command started despite attachment failure")
	}

	if manager.Count() != 0 {
		t.Fatal("failed process was registered")
	}
}
