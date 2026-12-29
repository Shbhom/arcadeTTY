package sdk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadContextPreservesZeroPersonalBest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "context.json")
	if err := os.WriteFile(path, []byte(`{"game":"demo","user":"alice","userBest":0,"userBestPresent":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARCADE_CONTEXT_FILE", path)
	ctx, err := LoadContext()
	if err != nil {
		t.Fatal(err)
	}
	if ctx.PersonalBest == nil || *ctx.PersonalBest != 0 {
		t.Fatalf("personal best = %#v", ctx.PersonalBest)
	}
}

func TestSubmitScoreUsesPlatformPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "score")
	t.Setenv("ARCADE_SCORE_FILE", path)
	if err := SubmitScore(42); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "42" {
		t.Fatalf("score = %q", data)
	}
}
