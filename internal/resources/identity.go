package resources

import (
	"fmt"
	"regexp"
)

var validGroupID = regexp.MustCompile(
	`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`,
)

func ValidateGroupID(id string) error {
	if !validGroupID.MatchString(id) {
		return fmt.Errorf(
			"%w: %q",
			ErrInvalidGroupID,
			id,
		)
	}

	return nil
}
