package process

import (
	"context"
	"testing"

	"github.com/shubhom/arcadeTTY/internal/resources"
)

type testResourceController struct{}

var _ resources.Controller = (*testResourceController)(nil)

func (c *testResourceController) Create(
	ctx context.Context,
	id string,
	limits resources.Limits,
) (resources.Group, error) {
	return resources.NewDevelopmentController().
		Create(ctx, id, limits)
}

func TestNewManagerDefaultController(t *testing.T) {
	manager := NewManager()

	if manager.controller == nil {
		t.Fatal("default resource controller is missing")
	}

	if manager.Count() != 0 {
		t.Fatal("new manager should be empty")
	}

	group, err := manager.controller.Create(
		context.Background(),
		"test-game",
		resources.DefaultGameLimits(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := group.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestNewManagerWithController(t *testing.T) {
	controller := &testResourceController{}

	manager, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	if manager.controller != controller {
		t.Fatal("injected controller was not retained")
	}

	if manager.Count() != 0 {
		t.Fatal("new manager should be empty")
	}

	if manager.closed {
		t.Fatal("new manager should accept processes")
	}
}

func TestNewManagerRejectsNilController(t *testing.T) {
	manager, err := NewManagerWithController(nil)

	if err == nil {
		t.Fatal("expected nil controller rejection")
	}

	if manager != nil {
		t.Fatal("invalid constructor returned a manager")
	}
}
