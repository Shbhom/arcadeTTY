package resources

import (
	"context"
	"errors"
	"os/exec"
	"testing"
)

func TestDevelopmentControllerCreate(t *testing.T) {
	controller := NewDevelopmentController()

	group, err := controller.Create(
		context.Background(),
		"game-123",
		DefaultGameLimits(),
	)

	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	if group == nil {
		t.Fatal("expected resource group")
	}
}

func TestDevelopmentControllerInvalidID(t *testing.T) {
	controller := NewDevelopmentController()

	group, err := controller.Create(
		context.Background(),
		"../invalid",
		DefaultGameLimits(),
	)

	if !errors.Is(err, ErrInvalidGroupID) {
		t.Fatalf("unexpected error: %v", err)
	}

	if group != nil {
		t.Fatal("unexpected resource group")
	}
}

func TestDevelopmentControllerInvalidLimits(t *testing.T) {
	controller := NewDevelopmentController()

	group, err := controller.Create(
		context.Background(),
		"game-123",
		Limits{},
	)

	if err == nil {
		t.Fatal("expected validation error")
	}

	if group != nil {
		t.Fatal("unexpected resource group")
	}
}

func TestDevelopmentControllerCancelledContext(t *testing.T) {
	controller := NewDevelopmentController()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	group, err := controller.Create(
		ctx,
		"game-123",
		DefaultGameLimits(),
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error: %v", err)
	}

	if group != nil {
		t.Fatal("unexpected resource group")
	}
}

func TestDevelopmentGroupLifecycle(t *testing.T) {
	controller := NewDevelopmentController()
	ctx := context.Background()

	group, err := controller.Create(
		ctx,
		"game-123",
		DefaultGameLimits(),
	)

	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("/bin/sh", "-c", "exit 0")

	if err := group.Attach(cmd); err != nil {
		t.Fatalf("attach command: %v", err)
	}

	if err := cmd.Run(); err != nil {
		t.Fatalf("run command: %v", err)
	}

	if err := group.Attach(cmd); err == nil {
		t.Fatal("expected already-started command rejection")
	}

	for i := 0; i < 10; i++ {
		if err := group.Kill(); err != nil {
			t.Fatalf("kill iteration %d: %v", i, err)
		}

		if err := group.Close(ctx); err != nil {
			t.Fatalf("close iteration %d: %v", i, err)
		}
	}
}

func TestDevelopmentGroupNilCommand(t *testing.T) {
	controller := NewDevelopmentController()

	group, err := controller.Create(
		context.Background(),
		"game-123",
		DefaultGameLimits(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if err := group.Attach(nil); err == nil {
		t.Fatal("expected nil command rejection")
	}
}
