package terminal

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/term"
)

func openTestPTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()

	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = slave.Close()
		_ = master.Close()
	})

	_, err = term.MakeRaw(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}

	return master, slave
}

func TestInputForwarding(t *testing.T) {
	master, slave := openTestPTY(t)

	reader, writer := io.Pipe()

	t.Cleanup(func() {
		_ = reader.Close()
		_ = writer.Close()
	})

	f, err := StartInputForwarder(slave, writer)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = writer.Close()
		_ = f.Stop()
	})

	expected := []byte("arcade-input")

	if _, err := master.Write(expected); err != nil {
		t.Fatal(err)
	}

	result := make(chan error, 1)

	go func() {
		actual := make([]byte, len(expected))

		_, err := io.ReadFull(reader, actual)
		if err != nil {
			result <- err
			return
		}

		if !bytes.Equal(actual, expected) {
			result <- errors.New("forwarded input mismatch")
			return
		}

		result <- nil
	}()

	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("input forwarding timed out")
	}

	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
}

func TestInputCancellation(t *testing.T) {
	_, slave := openTestPTY(t)

	f, err := StartInputForwarder(slave, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	// Give the forwarder time to enter a blocked read.
	time.Sleep(50 * time.Millisecond)

	stopped := make(chan error, 1)

	go func() {
		stopped <- f.Stop()
	}()

	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked terminal read was not interrupted")
	}

	select {
	case <-f.Done():
	default:
		t.Fatal("input forwarder is still running")
	}
}

func TestInputOwnershipHandover(t *testing.T) {
	master, slave := openTestPTY(t)

	for i := 0; i < 20; i++ {
		f, err := StartInputForwarder(
			slave,
			io.Discard,
		)

		if err != nil {
			t.Fatal(err)
		}

		if err := f.Stop(); err != nil {
			t.Fatalf(
				"handover %d failed: %v",
				i,
				err,
			)
		}
	}

	expected := []byte("menu-resumed")

	if _, err := master.Write(expected); err != nil {
		t.Fatal(err)
	}

	result := make(chan error, 1)

	go func() {
		actual := make([]byte, len(expected))

		_, err := io.ReadFull(slave, actual)
		if err != nil {
			result <- err
			return
		}

		if !bytes.Equal(actual, expected) {
			result <- errors.New("terminal input mismatch")
			return
		}

		result <- nil
	}()

	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("terminal input was not restored")
	}
}

func TestInputStopIdempotent(t *testing.T) {
	_, slave := openTestPTY(t)

	f, err := StartInputForwarder(slave, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 10; i++ {
		if err := f.Stop(); err != nil {
			t.Fatal(err)
		}
	}
}
