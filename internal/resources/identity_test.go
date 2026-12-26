package resources

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateGroupID(t *testing.T) {
	tests := []struct {
		name  string
		id    string
		valid bool
	}{
		{"random ID", "BKUTOADDCD3J2ZVPF7GFSUHZEL", true},
		{"simple ID", "game1", true},
		{"hyphen", "game-123", true},
		{"underscore", "game_123", true},
		{"minimum length", "a", true},
		{"maximum length", strings.Repeat("a", 64), true},

		{"empty", "", false},
		{"current directory", ".", false},
		{"parent directory", "..", false},
		{"path traversal", "../game", false},
		{"absolute path", "/tmp/game", false},
		{"nested path", "games/dino", false},
		{"backslash", `games\dino`, false},
		{"hidden directory", ".game", false},
		{"leading hyphen", "-game", false},
		{"leading underscore", "_game", false},
		{"whitespace", "game 123", false},
		{"newline", "game\n123", false},
		{"null byte", "game\x00", false},
		{"excessive length", strings.Repeat("a", 65), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateGroupID(tt.id)

			if tt.valid {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}

			if !errors.Is(err, ErrInvalidGroupID) {
				t.Fatalf(
					"expected ErrInvalidGroupID, got %v",
					err,
				)
			}
		})
	}
}
