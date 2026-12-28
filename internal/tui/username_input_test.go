package tui

import (
	"errors"
	"strings"
	"testing"

	dbstore "github.com/shubhom/arcadeTTY/internal/store"
)

func TestUsernameInput(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current string
		input   string
		want    string
		invalid bool
	}{
		{"partial", "", "a", "a", false},
		{"valid paste", "abc", "Def_9-", "abcDef_9-", false},
		{"maximum length", strings.Repeat("a", 19), "b", strings.Repeat("a", 19) + "b", false},
		{"oversized paste", strings.Repeat("a", 19), "bc", strings.Repeat("a", 19), true},
		{"full buffer", strings.Repeat("a", 20), "b", strings.Repeat("a", 20), true},
		{"large paste", "", strings.Repeat("x", 4096), "", true},
		{"escape sequence", "user", "\x1b[31m", "user", true},
		{"control character", "user", "\x00", "user", true},
		{"newline", "user", "a\nb", "user", true},
		{"Unicode", "user", "é", "user", true},
		{"whitespace", "user", " abc", "user", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := appendUsernameText(tc.current, tc.input)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if tc.invalid {
				if !errors.Is(err, dbstore.ErrInvalidUsername) {
					t.Fatalf("expected invalid username, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
