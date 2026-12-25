package terminal

import (
	"errors"
	"os"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

func newDescriptorTestFile(t *testing.T) *os.File {
	t.Helper()

	file, err := os.CreateTemp(t.TempDir(), "descriptor-*")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = file.Close()
	})

	return file
}

func newTestDescriptor(
	t *testing.T,
	file *os.File,
) *Descriptor {
	t.Helper()

	d, err := DuplicateDescriptor(file)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})

	return d
}

func TestDescriptorDuplication(t *testing.T) {
	file := newDescriptorTestFile(t)
	d := newTestDescriptor(t, file)

	if d.FD() == int(file.Fd()) {
		t.Fatal("duplicate has the original descriptor number")
	}
}

func TestDescriptorCloseOnExec(t *testing.T) {
	file := newDescriptorTestFile(t)
	d := newTestDescriptor(t, file)

	flags, err := unix.FcntlInt(
		uintptr(d.FD()),
		unix.F_GETFD,
		0,
	)
	if err != nil {
		t.Fatal(err)
	}

	if flags&unix.FD_CLOEXEC == 0 {
		t.Fatal("FD_CLOEXEC is not enabled")
	}
}

func TestDescriptorSurvivesOriginalClose(t *testing.T) {
	file := newDescriptorTestFile(t)
	d := newTestDescriptor(t, file)

	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	data := []byte("descriptor still works")

	n, err := unix.Write(d.FD(), data)
	if err != nil {
		t.Fatal(err)
	}

	if n != len(data) {
		t.Fatalf("expected %d bytes, got %d", len(data), n)
	}
}

func TestDescriptorClosePreservesOriginal(t *testing.T) {
	file := newDescriptorTestFile(t)
	d := newTestDescriptor(t, file)

	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := file.WriteString("original still works"); err != nil {
		t.Fatal(err)
	}
}

func TestDescriptorClosedSource(t *testing.T) {
	file := newDescriptorTestFile(t)

	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	d, err := DuplicateDescriptor(file)
	if err == nil {
		_ = d.Close()
		t.Fatal("expected duplication to fail")
	}
}

func TestDescriptorNilSource(t *testing.T) {
	_, err := DuplicateDescriptor(nil)
	if err == nil {
		t.Fatal("expected nil source error")
	}
}

func TestDescriptorIdempotentClose(t *testing.T) {
	file := newDescriptorTestFile(t)
	d := newTestDescriptor(t, file)

	for i := 0; i < 20; i++ {
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDescriptorConcurrentClose(t *testing.T) {
	file := newDescriptorTestFile(t)
	d := newTestDescriptor(t, file)

	var wg sync.WaitGroup

	for i := 0; i < 50; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			if err := d.Close(); err != nil {
				t.Error(err)
			}
		}()
	}

	wg.Wait()
}

func TestDescriptorConcurrentSourceClose(t *testing.T) {
	for i := 0; i < 50; i++ {
		file := newDescriptorTestFile(t)

		done := make(chan struct{})

		go func() {
			defer close(done)
			_ = file.Close()
		}()

		d, err := DuplicateDescriptor(file)

		<-done

		if err != nil {
			// Closing the source before duplication is valid.
			continue
		}

		// Successful duplication must remain valid even
		// after the original file has been closed.
		_, writeErr := unix.Write(d.FD(), []byte("test"))
		closeErr := d.Close()

		if err := errors.Join(writeErr, closeErr); err != nil {
			t.Fatal(err)
		}
	}
}
