package arcade

import (
	"errors"
	"testing"

	"github.com/shubhom/arcadeTTY/internal/resources"
)

func TestServerResourceInitialization(t *testing.T) {
	t.Setenv("ARCADE_ENV", "development")

	manager, err := newGameProcessManager(
		resources.NewController,
	)

	if err != nil {
		t.Fatal(err)
	}

	if manager == nil {
		t.Fatal("resource manager was not initialized")
	}

	if manager.Count() != 0 {
		t.Fatal("new resource manager is not empty")
	}
}

func TestServerResourceInitializationFailure(t *testing.T) {
	expectedErr := errors.New("resource initialization failed")

	manager, err := newGameProcessManager(
		func() (resources.Controller, error) {
			return nil, expectedErr
		},
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("initialization error was lost: %v", err)
	}

	if manager != nil {
		t.Fatal("manager initialized despite resource failure")
	}
}

func TestServerResourceInvalidEnvironment(t *testing.T) {
	t.Setenv("ARCADE_ENV", "invalid")

	manager, err := newGameProcessManager(
		resources.NewController,
	)

	if err == nil {
		t.Fatal("invalid environment was accepted")
	}

	if manager != nil {
		t.Fatal("unexpected resource manager")
	}
}
