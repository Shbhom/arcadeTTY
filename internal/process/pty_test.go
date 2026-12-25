package process

import (
	"sync"
	"testing"

	"github.com/creack/pty"
)

func TestResizePTYDimensions(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}

	defer master.Close()
	defer slave.Close()

	if err := resizePTY(master, 45, 150); err != nil {
		t.Fatal(err)
	}

	size, err := pty.GetsizeFull(master)
	if err != nil {
		t.Fatal(err)
	}

	if size.Rows != 45 || size.Cols != 150 {
		t.Fatalf(
			"unexpected dimensions: %dx%d",
			size.Rows,
			size.Cols,
		)
	}
}

func TestResizePTYInvalidDimensions(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}

	defer master.Close()
	defer slave.Close()

	tests := []struct {
		rows uint16
		cols uint16
	}{
		{0, 80},
		{24, 0},
		{0, 0},
	}

	for _, tt := range tests {
		err := resizePTY(master, tt.rows, tt.cols)

		if err == nil {
			t.Errorf(
				"expected error for dimensions %dx%d",
				tt.rows,
				tt.cols,
			)
		}
	}
}

func TestResizePTYNilMaster(t *testing.T) {
	if err := resizePTY(nil, 24, 80); err == nil {
		t.Fatal("expected nil PTY error")
	}
}

func TestResizePTYClosedMaster(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}

	defer slave.Close()

	if err := master.Close(); err != nil {
		t.Fatal(err)
	}

	if err := resizePTY(master, 24, 80); err == nil {
		t.Fatal("expected closed PTY error")
	}
}

func TestResizePTYConcurrentClose(t *testing.T) {
	for i := 0; i < 50; i++ {
		master, slave, err := pty.Open()
		if err != nil {
			t.Fatal(err)
		}

		var wg sync.WaitGroup

		start := make(chan struct{})

		wg.Add(2)

		go func() {
			defer wg.Done()
			<-start

			for j := 0; j < 20; j++ {
				err := resizePTY(
					master,
					uint16(24+j),
					uint16(80+j),
				)

				if err != nil {
					// Concurrent closure is valid.
					return
				}
			}
		}()

		go func() {
			defer wg.Done()
			<-start

			if err := master.Close(); err != nil {
				t.Error(err)
			}
		}()

		close(start)

		wg.Wait()

		if err := resizePTY(master, 24, 80); err == nil {
			t.Error("resize succeeded after closure")
		}

		if err := slave.Close(); err != nil {
			t.Error(err)
		}
	}
}
