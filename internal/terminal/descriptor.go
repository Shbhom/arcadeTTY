package terminal

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

type Descriptor struct {
	fd int

	closeOnce sync.Once
	closeErr  error
}

var ErrDescriptorUnavailable = errors.New(
	"descriptor unavailable",
)

// DuplicateDescriptor creates an independently owned descriptor.
// The original file remains owned by its caller.
func DuplicateDescriptor(file *os.File) (*Descriptor, error) {
	if file == nil {
		return nil, errors.New("source file is required")
	}

	raw, err := file.SyscallConn()
	if err != nil {
		return nil, fmt.Errorf(
			"%w: get source descriptor: %w",
			ErrDescriptorUnavailable,
			err,
		)
	}

	var duplicatedFD int
	var duplicateErr error

	err = raw.Control(func(fd uintptr) {
		duplicatedFD, duplicateErr = unix.FcntlInt(
			fd,
			unix.F_DUPFD_CLOEXEC,
			0,
		)
	})

	if err != nil {
		return nil, fmt.Errorf(
			"%w: access source descriptor: %w",
			ErrDescriptorUnavailable,
			err,
		)
	}

	if duplicateErr != nil {
		return nil, fmt.Errorf(
			"%w: duplicate descriptor: %w",
			ErrDescriptorUnavailable,
			duplicateErr,
		)
	}

	return &Descriptor{
		fd: duplicatedFD,
	}, nil
}

// FD returns the owned descriptor.
// The caller must not use it after Close.
func (d *Descriptor) FD() int {
	return d.fd
}

// Close releases the duplicated descriptor.
// It does not close the original source file.
func (d *Descriptor) Close() error {
	d.closeOnce.Do(func() {
		d.closeErr = unix.Close(d.fd)
	})

	return d.closeErr
}
