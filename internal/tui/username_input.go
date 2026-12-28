package tui

import dbstore "github.com/shubhom/arcadeTTY/internal/store"

// appendUsernameText treats each input event as an atomic edit. Invalid
// pasted content is rejected, rather than being silently truncated or altered.
func appendUsernameText(current, text string) (string, error) {
	if len(current) > dbstore.UsernameMaxLength ||
		len(text) > dbstore.UsernameMaxLength-len(current) {
		return current, dbstore.ErrInvalidUsername
	}

	if err := dbstore.ValidateUsernameInput(text); err != nil {
		return current, err
	}

	return current + text, nil
}
