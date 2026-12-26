package resources

import "testing"

func TestValidateCgroupRoot(t *testing.T) {
	const root = "/sys/fs/cgroup/system.slice/arcadetty.service"

	tests := []struct {
		name     string
		actual   string
		expected string
		valid    bool
	}{
		{"matching root", root, root, true},
		{"missing configuration", root, "", false},
		{"different root", root, "/sys/fs/cgroup/other.service", false},
		{"filesystem root", "/sys/fs/cgroup", "/sys/fs/cgroup", false},
		{"outside mount", "/tmp/arcade", "/tmp/arcade", false},
		{"relative path", "arcade", "arcade", false},
		{"traversal", root, "/sys/fs/cgroup/../arcade", false},
		{"trailing slash", root, root + "/", false},
		{"already nested", root + "/server", root, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCgroupRoot(tt.actual, tt.expected)

			if (err == nil) != tt.valid {
				t.Fatalf("unexpected validation result: %v", err)
			}
		})
	}
}

func TestValidateControllers(t *testing.T) {
	tests := []struct {
		name    string
		content string
		valid   bool
	}{
		{"required controllers", "cpu memory pids", true},
		{"additional controllers", "cpuset cpu io memory pids", true},
		{"different order", "pids memory cpu", true},
		{"whitespace", "cpu\tmemory\npids\n", true},
		{"missing cpu", "memory pids", false},
		{"missing memory", "cpu pids", false},
		{"missing pids", "cpu memory", false},
		{"partial match", "cpuacct memory pids", false},
		{"empty", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateControllers(tt.content)

			if (err == nil) != tt.valid {
				t.Fatalf("unexpected validation result: %v", err)
			}
		})
	}
}

func TestValidateExclusiveProcess(t *testing.T) {
	tests := []struct {
		name    string
		content string
		pid     int
		valid   bool
	}{
		{"exclusive process", "12345\n", 12345, true},
		{"whitespace", " 12345 \n", 12345, true},
		{"empty group", "", 12345, false},
		{"different process", "54321\n", 12345, false},
		{"multiple processes", "12345\n54321\n", 12345, false},
		{"duplicate PID", "12345\n12345\n", 12345, false},
		{"invalid content", "abc\n", 12345, false},
		{"zero PID", "0\n", 0, false},
		{"negative PID", "-1\n", -1, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateExclusiveProcess(tt.content, tt.pid)

			if (err == nil) != tt.valid {
				t.Fatalf("unexpected validation result: %v", err)
			}
		})
	}
}
