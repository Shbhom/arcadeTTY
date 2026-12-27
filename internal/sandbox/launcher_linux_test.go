//go:build linux

package sandbox

import (
	"os"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Synthetic filesystem metadata allows us to test
// ownership policies without modifying real files
// or requiring elevated privileges.
type sandboxFileInfo struct {
	mode os.FileMode
	stat any
}

func (f sandboxFileInfo) Name() string {
	return "bwrap"
}

func (f sandboxFileInfo) Size() int64 {
	return 1024
}

func (f sandboxFileInfo) Mode() os.FileMode {
	return f.mode
}

func (f sandboxFileInfo) ModTime() time.Time {
	return time.Time{}
}

func (f sandboxFileInfo) IsDir() bool {
	return f.mode.IsDir()
}

func (f sandboxFileInfo) Sys() any {
	return f.stat
}

func TestValidateBubblewrapExecutable(t *testing.T) {
	tests := []struct {
		name    string
		mode    os.FileMode
		uid     uint32
		wantErr bool
	}{
		{
			name: "trusted executable",
			mode: 0o755,
			uid:  0,
		},
		{
			name:    "not executable",
			mode:    0o644,
			wantErr: true,
		},
		{
			name:    "untrusted owner",
			mode:    0o755,
			uid:     1000,
			wantErr: true,
		},
		{
			name:    "group writable",
			mode:    0o775,
			wantErr: true,
		},
		{
			name:    "world writable",
			mode:    0o757,
			wantErr: true,
		},
		{
			name:    "setuid",
			mode:    0o755 | os.ModeSetuid,
			wantErr: true,
		},
		{
			name:    "setgid",
			mode:    0o755 | os.ModeSetgid,
			wantErr: true,
		},
		{
			name:    "symbolic link",
			mode:    0o777 | os.ModeSymlink,
			wantErr: true,
		},
		{
			name:    "directory",
			mode:    0o755 | os.ModeDir,
			wantErr: true,
		},
		{
			name:    "named pipe",
			mode:    0o755 | os.ModeNamedPipe,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := sandboxFileInfo{
				mode: tt.mode,
				stat: &syscall.Stat_t{
					Uid: tt.uid,
				},
			}

			err := validateBubblewrapExecutable(info)

			if (err != nil) != tt.wantErr {
				t.Fatalf(
					"unexpected validation result: %v",
					err,
				)
			}
		})
	}
}

func TestValidateBubblewrapDirectory(t *testing.T) {
	tests := []struct {
		name    string
		mode    os.FileMode
		uid     uint32
		wantErr bool
	}{
		{
			name: "trusted directory",
			mode: 0o755 | os.ModeDir,
		},
		{
			name:    "untrusted directory owner",
			mode:    0o755 | os.ModeDir,
			uid:     1000,
			wantErr: true,
		},
		{
			name:    "group writable",
			mode:    0o775 | os.ModeDir,
			wantErr: true,
		},
		{
			name:    "world writable",
			mode:    0o777 | os.ModeDir,
			wantErr: true,
		},
		{
			name:    "symbolic link",
			mode:    0o777 | os.ModeSymlink,
			wantErr: true,
		},
		{
			name:    "regular file",
			mode:    0o755,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := sandboxFileInfo{
				mode: tt.mode,
				stat: &syscall.Stat_t{
					Uid: tt.uid,
				},
			}

			err := validateBubblewrapDirectory(
				info,
				"/usr/bin",
			)

			if (err != nil) != tt.wantErr {
				t.Fatalf(
					"unexpected validation result: %v",
					err,
				)
			}
		})
	}
}

func TestValidateBubblewrapMissingOwnership(t *testing.T) {
	info := sandboxFileInfo{
		mode: 0o755,
		stat: nil,
	}

	if err := validateBubblewrapExecutable(info); err == nil {
		t.Fatal("missing ownership metadata accepted")
	}
}

func TestValidateBubblewrapCapabilities(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		wantErr bool
	}{
		{
			name:    "capability attribute present",
			err:     nil,
			wantErr: true,
		},
		{
			name: "no capabilities",
			err:  unix.ENODATA,
		},
		{
			name: "unsupported attributes",
			err:  unix.ENOTSUP,
		},
		{
			name:    "permission denied",
			err:     unix.EPERM,
			wantErr: true,
		},
		{
			name:    "missing executable",
			err:     unix.ENOENT,
			wantErr: true,
		},
		{
			name:    "filesystem error",
			err:     unix.EIO,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateBubblewrapCapabilities(tt.err)

			if (err != nil) != tt.wantErr {
				t.Fatalf(
					"unexpected validation result: %v",
					err,
				)
			}
		})
	}
}

func TestProductionLauncherRejectsRoot(t *testing.T) {
	if os.Getuid() != 0 && os.Geteuid() != 0 {
		t.Skip("test requires root execution")
	}

	launcher, err := newProductionLauncher()

	if err == nil {
		t.Fatal("production launcher accepted root execution")
	}

	if launcher != nil {
		t.Fatal("root execution returned a launcher")
	}
}
