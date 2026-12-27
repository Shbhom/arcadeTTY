package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDevelopmentStorage(t *testing.T) {
	for _, mode := range []string{
		"",
		"development",
	} {
		t.Setenv("ARCADE_ENV", mode)

		if err := ValidateStorage(); err != nil {
			t.Fatal(err)
		}

		w, err := New()
		if err != nil {
			t.Fatal(err)
		}

		if filepath.Dir(w.Path()) !=
			filepath.Clean(os.TempDir()) {
			t.Errorf(
				"unexpected development workspace: %s",
				w.Path(),
			)
		}

		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInvalidStorageEnvironment(t *testing.T) {
	t.Setenv("ARCADE_ENV", "invalid")

	if err := ValidateStorage(); err == nil {
		t.Fatal("invalid environment accepted")
	}

	w, err := New()
	if err == nil {
		_ = w.Close()
		t.Fatal("invalid environment created workspace")
	}
}
