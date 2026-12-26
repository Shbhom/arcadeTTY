//go:build !linux

package resources

import (
	"errors"
	"testing"
)

func TestUnsupportedProductionController(t *testing.T) {
	t.Setenv("ARCADE_ENV", "production")

	controller, err := NewController()

	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unexpected error: %v", err)
	}

	if controller != nil {
		t.Fatal("unexpected production controller")
	}
}
