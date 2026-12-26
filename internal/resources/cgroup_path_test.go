package resources

import "testing"

func TestParseCgroupPath(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "systemd service",
			content: "0::/system.slice/arcadetty.service\n",
			want:    "/sys/fs/cgroup/system.slice/arcadetty.service",
		},
		{
			name:    "custom slice",
			content: "0::/arcade.slice/arcadetty.service\n",
			want:    "/sys/fs/cgroup/arcade.slice/arcadetty.service",
		},
		{
			name:    "nested cgroup",
			content: "0::/system.slice/arcadetty.service/server\n",
			want:    "/sys/fs/cgroup/system.slice/arcadetty.service/server",
		},
		{
			name:    "mixed entries",
			content: "2:cpu:/legacy\n0::/arcadetty.service\n",
			want:    "/sys/fs/cgroup/arcadetty.service",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseCgroupPath(tt.content)

			if err != nil {
				t.Fatal(err)
			}

			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseInvalidCgroupPath(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{"empty", ""},
		{"legacy cgroup", "2:cpu:/arcade\n"},
		{"root cgroup", "0::/\n"},
		{"relative path", "0::arcade\n"},
		{"path traversal", "0::/system.slice/../arcade\n"},
		{"parent traversal", "0::/../../arcade\n"},
		{"duplicate separator", "0::/system.slice//arcade\n"},
		{"trailing separator", "0::/arcade/\n"},
		{"null byte", "0::/arcade\x00\n"},
		{"malformed entry", "invalid"},
		{"empty path", "0::\n"},
		{"duplicate entries", "0::/arcade\n0::/other\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseCgroupPath(tt.content)

			if err == nil {
				t.Fatal("expected validation error")
			}

			if got != "" {
				t.Fatalf("unexpected cgroup path: %q", got)
			}
		})
	}
}
