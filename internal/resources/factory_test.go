package resources

import (
	"errors"
	"testing"
)

func TestDevelopmentControllerSelection(t *testing.T) {
	for _, env := range []string{"", "development"} {
		t.Run(env, func(t *testing.T) {
			controller, err := selectController(
				env,
				func() (Controller, error) {
					t.Fatal("production factory must not be called")
					return nil, nil
				},
			)

			if err != nil {
				t.Fatal(err)
			}

			if _, ok := controller.(*developmentController); !ok {
				t.Fatal("expected development controller")
			}
		})
	}
}

func TestProductionControllerSelection(t *testing.T) {
	// Test double used only to verify factory selection.
	expected := NewDevelopmentController()
	calls := 0

	controller, err := selectController(
		"production",
		func() (Controller, error) {
			calls++
			return expected, nil
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if controller != expected {
		t.Fatal("expected controller returned by production factory")
	}

	if calls != 1 {
		t.Fatalf("expected one factory call, got %d", calls)
	}
}

func TestProductionControllerNoFallback(t *testing.T) {
	expectedErr := errors.New("cgroup initialization failed")

	controller, err := selectController(
		"production",
		func() (Controller, error) {
			return nil, expectedErr
		},
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("unexpected error: %v", err)
	}

	if controller != nil {
		t.Fatal("production must not fall back to development")
	}
}

func TestProductionControllerNil(t *testing.T) {
	controller, err := selectController(
		"production",
		func() (Controller, error) {
			return nil, nil
		},
	)

	if err == nil {
		t.Fatal("expected initialization error")
	}

	if controller != nil {
		t.Fatal("unexpected controller")
	}
}

func TestInvalidControllerEnvironment(t *testing.T) {
	environments := []string{
		"prod",
		"dev",
		"Production",
		"DEVELOPMENT",
		" production",
		"production ",
		"staging",
	}

	for _, env := range environments {
		t.Run(env, func(t *testing.T) {
			controller, err := selectController(
				env,
				func() (Controller, error) {
					t.Fatal("production factory must not be called")
					return nil, nil
				},
			)

			if err == nil {
				t.Fatal("expected invalid environment error")
			}

			if controller != nil {
				t.Fatal("unexpected controller")
			}
		})
	}
}

func TestNewControllerDevelopment(t *testing.T) {
	t.Setenv("ARCADE_ENV", "development")

	controller, err := NewController()
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := controller.(*developmentController); !ok {
		t.Fatal("expected development controller")
	}
}
