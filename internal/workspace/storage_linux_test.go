//go:build linux

package workspace

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestStorageFilesystemValidation(t *testing.T) {
	valid := unix.Statfs_t{
		Type:   unix.TMPFS_MAGIC,
		Bsize:  4096,
		Frsize: 4096,
		Blocks: 32768,
		Files:  4096,
		Flags: unix.ST_NOSUID |
			unix.ST_NODEV |
			unix.ST_NOEXEC,
	}

	tests := []struct {
		name    string
		modify  func(*unix.Statfs_t)
		wantErr bool
	}{
		{
			name: "valid",
		},
		{
			name: "smaller capacity",
			modify: func(s *unix.Statfs_t) {
				s.Blocks = 16384
			},
		},
		{
			name: "wrong filesystem",
			modify: func(s *unix.Statfs_t) {
				s.Type = 0
			},
			wantErr: true,
		},
		{
			name: "missing nosuid",
			modify: func(s *unix.Statfs_t) {
				s.Flags &^= unix.ST_NOSUID
			},
			wantErr: true,
		},
		{
			name: "missing nodev",
			modify: func(s *unix.Statfs_t) {
				s.Flags &^= unix.ST_NODEV
			},
			wantErr: true,
		},
		{
			name: "missing noexec",
			modify: func(s *unix.Statfs_t) {
				s.Flags &^= unix.ST_NOEXEC
			},
			wantErr: true,
		},
		{
			name: "read-only filesystem",
			modify: func(s *unix.Statfs_t) {
				s.Flags |= unix.ST_RDONLY
			},
			wantErr: true,
		},
		{
			name: "zero capacity",
			modify: func(s *unix.Statfs_t) {
				s.Blocks = 0
			},
			wantErr: true,
		},
		{
			name: "excessive capacity",
			modify: func(s *unix.Statfs_t) {
				s.Blocks++
			},
			wantErr: true,
		},
		{
			name: "invalid fragment size",
			modify: func(s *unix.Statfs_t) {
				s.Frsize = 0
			},
			wantErr: true,
		},
		{
			name: "unlimited inodes",
			modify: func(s *unix.Statfs_t) {
				s.Files = 0
			},
			wantErr: true,
		},
		{
			name: "excessive inodes",
			modify: func(s *unix.Statfs_t) {
				s.Files++
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stat := valid

			if tt.modify != nil {
				tt.modify(&stat)
			}

			err := validateStorageFilesystem(stat)

			if (err != nil) != tt.wantErr {
				t.Fatalf(
					"unexpected validation result: %v",
					err,
				)
			}
		})
	}
}
