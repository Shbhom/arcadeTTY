package store

import (
	"errors"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	UsernameMinLength = 3
	UsernameMaxLength = 20
)

var (
	ErrInvalidUsername    = errors.New("3-20 characters: letters, numbers, _ or -")
	ErrIdentityRegistered = errors.New("SSH identity already registered")
	ErrUserNotFound       = errors.New("user not found")
)

// ValidateUsernameInput accepts partial usernames while the user is typing.
// Only ASCII characters from the allowed alphabet can reach the terminal.
func ValidateUsernameInput(username string) error {
	if len(username) > UsernameMaxLength {
		return ErrInvalidUsername
	}

	for i := 0; i < len(username); i++ {
		c := username[i]
		if (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '_' || c == '-' {
			continue
		}

		return ErrInvalidUsername
	}

	return nil
}

// ValidateUsername applies the complete registration and rename policy.
func ValidateUsername(username string) error {
	if len(username) < UsernameMinLength {
		return ErrInvalidUsername
	}

	return ValidateUsernameInput(username)
}

func isUniqueConstraint(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) &&
		sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}
