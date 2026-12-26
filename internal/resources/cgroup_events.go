package resources

import (
	"fmt"
	"strings"
)

func parseCgroupPopulated(content string) (bool, error) {
	var found bool
	var populated bool

	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)

		if len(fields) == 0 || fields[0] != "populated" {
			continue
		}

		if found {
			return false, fmt.Errorf(
				"duplicate populated event",
			)
		}

		if len(fields) != 2 {
			return false, fmt.Errorf(
				"invalid populated event: %q",
				line,
			)
		}

		switch fields[1] {
		case "0":
			populated = false
		case "1":
			populated = true
		default:
			return false, fmt.Errorf(
				"invalid populated value: %q",
				fields[1],
			)
		}

		found = true
	}

	if !found {
		return false, fmt.Errorf(
			"populated event not found",
		)
	}

	return populated, nil
}
