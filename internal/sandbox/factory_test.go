package sandbox

import (
	"errors"
	"testing"
)

type testProductionLauncher struct{}

func (l *testProductionLauncher) Build(
	cfg Config,
) (Command, error) {
	return BuildLinuxCommand(cfg)
}

func TestDevelopmentLauncherSelection(t *testing.T) {
	for _, env := range []string{"", "development"} {
		t.Run(env, func(t *testing.T) {
			launcher, err := selectLauncher(
				env,
				func() (Launcher, error) {
					t.Fatal("production factory must not be called")
					return nil, nil
				},
			)

			if err != nil {
				t.Fatal(err)
			}

			if _, ok := launcher.(*developmentLauncher); !ok {
				t.Fatal("expected development launcher")
			}
		})
	}
}

func TestProductionLauncherSelection(t *testing.T) {
	expected := &testProductionLauncher{}
	calls := 0

	launcher, err := selectLauncher(
		"production",
		func() (Launcher, error) {
			calls++
			return expected, nil
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if launcher != expected {
		t.Fatal("production launcher was not retained")
	}

	if calls != 1 {
		t.Fatalf("expected one factory call, got %d", calls)
	}
}

func TestProductionLauncherNoFallback(t *testing.T) {
	expectedErr := errors.New(
		"sandbox initialization failed",
	)

	launcher, err := selectLauncher(
		"production",
		func() (Launcher, error) {
			return nil, expectedErr
		},
	)

	if !errors.Is(err, expectedErr) {
		t.Fatalf("unexpected error: %v", err)
	}

	if launcher != nil {
		t.Fatal("production must not fall back to development")
	}
}

func TestProductionLauncherNil(t *testing.T) {
	launcher, err := selectLauncher(
		"production",
		func() (Launcher, error) {
			return nil, nil
		},
	)

	if err == nil {
		t.Fatal("expected initialization error")
	}

	if launcher != nil {
		t.Fatal("unexpected launcher")
	}
}

func TestInvalidLauncherEnvironment(t *testing.T) {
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
			launcher, err := selectLauncher(
				env,
				func() (Launcher, error) {
					t.Fatal("production factory must not be called")
					return nil, nil
				},
			)

			if err == nil {
				t.Fatal("expected invalid environment error")
			}

			if launcher != nil {
				t.Fatal("unexpected launcher")
			}
		})
	}
}

func TestNewLauncherDevelopment(t *testing.T) {
	t.Setenv("ARCADE_ENV", "development")

	launcher, err := NewLauncher()
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := launcher.(*developmentLauncher); !ok {
		t.Fatal("expected development launcher")
	}
}
