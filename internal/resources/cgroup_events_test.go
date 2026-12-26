package resources

import "testing"

func TestParseCgroupPopulated(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		populated bool
		valid     bool
	}{
		{
			"populated",
			"populated 1\nfrozen 0\n",
			true,
			true,
		},
		{
			"empty",
			"populated 0\nfrozen 0\n",
			false,
			true,
		},
		{
			"different order",
			"frozen 0\npopulated 1\n",
			true,
			true,
		},
		{
			"additional events",
			"populated 0\nfrozen 0\nunknown 1\n",
			false,
			true,
		},
		{
			"whitespace",
			" populated\t1 \n",
			true,
			true,
		},
		{"missing event", "frozen 0\n", false, false},
		{"empty content", "", false, false},
		{"invalid value", "populated 2\n", false, false},
		{"negative value", "populated -1\n", false, false},
		{"missing value", "populated\n", false, false},
		{"invalid text", "populated yes\n", false, false},
		{"extra fields", "populated 1 0\n", false, false},
		{
			"duplicate event",
			"populated 1\npopulated 0\n",
			false,
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			populated, err := parseCgroupPopulated(
				tt.content,
			)

			if (err == nil) != tt.valid {
				t.Fatalf(
					"unexpected validation result: %v",
					err,
				)
			}

			if tt.valid && populated != tt.populated {
				t.Fatalf(
					"got populated=%t, want %t",
					populated,
					tt.populated,
				)
			}
		})
	}
}
