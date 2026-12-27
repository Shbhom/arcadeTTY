//go:build !linux

package sandbox

import (
	"errors"
	"testing"
)

func TestProductionLauncherUnsupportedPlatform(t *testing.T) {
	t.Setenv("ARCADE_ENV", "production")

	launcher, err := NewLauncher()

	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unexpected error: %v", err)
	}

	if launcher != nil {
		t.Fatal("unsupported platform returned a launcher")
	}
}
