package workspace

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func newTestWorkspace(t *testing.T) *Workspace {
	t.Helper()

	w, err := New()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})

	return w
}

func TestWorkspaceCreation(t *testing.T) {
	w := newTestWorkspace(t)

	info, err := os.Stat(w.Path())
	if err != nil {
		t.Fatal(err)
	}

	if !info.IsDir() {
		t.Fatal("workspace is not a directory")
	}

	if info.Mode().Perm() != 0o700 {
		t.Fatalf(
			"unexpected permissions: %o",
			info.Mode().Perm(),
		)
	}

	if filepath.Dir(w.ContextPath()) != w.Path() {
		t.Fatal("context file is outside workspace")
	}

	if filepath.Dir(w.ScorePath()) != w.Path() {
		t.Fatal("score file is outside workspace")
	}
}

func TestWorkspaceUniquePaths(t *testing.T) {
	first := newTestWorkspace(t)
	second := newTestWorkspace(t)

	if first.Path() == second.Path() {
		t.Fatal("workspace paths are identical")
	}
}

func TestWorkspaceWriteContext(t *testing.T) {
	w := newTestWorkspace(t)

	expected := map[string]string{
		"game": "dino",
		"user": "player-one",
	}

	if err := w.WriteContext(expected); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(w.ContextPath())
	if err != nil {
		t.Fatal(err)
	}

	var actual map[string]string

	if err := json.Unmarshal(data, &actual); err != nil {
		t.Fatal(err)
	}

	for key, value := range expected {
		if actual[key] != value {
			t.Errorf(
				"expected %s=%s, got %s",
				key,
				value,
				actual[key],
			)
		}
	}

	info, err := os.Stat(w.ContextPath())
	if err != nil {
		t.Fatal(err)
	}

	if info.Mode().Perm() != 0o600 {
		t.Fatalf(
			"unexpected context permissions: %o",
			info.Mode().Perm(),
		)
	}
}

func TestWorkspaceInvalidContext(t *testing.T) {
	w := newTestWorkspace(t)

	err := w.WriteContext(make(chan int))

	if err == nil {
		t.Fatal("expected JSON serialization error")
	}
}

func TestWorkspaceReadScore(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    int
		wantErr bool
	}{
		{"positive", "150", 150, false},
		{"zero", "0", 0, false},
		{"whitespace", " 250\n", 250, false},
		{"negative", "-10", 0, true},
		{"invalid", "abc", 0, true},
		{"empty", "", 0, true},
		{"decimal", "12.5", 0, true},
		{"overflow", "999999999999999999999999", 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newTestWorkspace(t)

			if err := os.WriteFile(
				w.ScorePath(),
				[]byte(tt.content),
				0o600,
			); err != nil {
				t.Fatal(err)
			}

			score, err := w.ReadScore()

			if (err != nil) != tt.wantErr {
				t.Fatalf("unexpected error: %v", err)
			}

			if score != tt.want {
				t.Fatalf(
					"expected %d, got %d",
					tt.want,
					score,
				)
			}
		})
	}
}

func TestWorkspaceMissingScore(t *testing.T) {
	w := newTestWorkspace(t)

	score, err := w.ReadScore()
	if err != nil {
		t.Fatal(err)
	}

	if score != 0 {
		t.Fatalf("expected zero, got %d", score)
	}
}

func TestWorkspaceCleanup(t *testing.T) {
	w := newTestWorkspace(t)

	if err := w.WriteContext(
		map[string]string{"game": "dino"},
	); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		w.ScorePath(),
		[]byte("100"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	_, err := os.Stat(w.Path())

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("workspace still exists: %v", err)
	}
}

func TestWorkspaceIdempotentCleanup(t *testing.T) {
	w := newTestWorkspace(t)

	for i := 0; i < 10; i++ {
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWorkspaceConcurrentCleanup(t *testing.T) {
	w := newTestWorkspace(t)

	var wg sync.WaitGroup

	for i := 0; i < 50; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			if err := w.Close(); err != nil {
				t.Error(err)
			}
		}()
	}

	wg.Wait()

	_, err := os.Stat(w.Path())

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("workspace still exists: %v", err)
	}
}

func TestWorkspaceIsolation(t *testing.T) {
	first := newTestWorkspace(t)
	second := newTestWorkspace(t)

	if err := os.WriteFile(
		first.ScorePath(),
		[]byte("100"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		second.ScorePath(),
		[]byte("200"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	score, err := second.ReadScore()
	if err != nil {
		t.Fatal(err)
	}

	if score != 200 {
		t.Fatalf("expected 200, got %d", score)
	}
}
