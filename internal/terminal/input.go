package terminal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/muesli/cancelreader"
)

var ErrInputNotInterruptible = errors.New(
	"terminal input could not be interrupted",
)

type InputForwarder struct {
	reader cancelreader.CancelReader

	done chan struct{}

	mu  sync.RWMutex
	err error

	stopOnce sync.Once
	stopErr  error
}

func StartInputForwarder(
	src *os.File,
	dst io.Writer,
) (*InputForwarder, error) {
	if src == nil {
		return nil, errors.New("input source is required")
	}

	if dst == nil {
		return nil, errors.New("input destination is required")
	}

	reader, err := cancelreader.NewReader(src)
	if err != nil {
		return nil, fmt.Errorf(
			"create cancellable input reader: %w",
			err,
		)
	}

	f := &InputForwarder{
		reader: reader,
		done:   make(chan struct{}),
	}

	go f.forward(dst)

	return f, nil
}

func (f *InputForwarder) forward(dst io.Writer) {
	_, err := io.Copy(dst, f.reader)

	if errors.Is(err, cancelreader.ErrCanceled) {
		err = nil
	}

	f.mu.Lock()
	f.err = err
	f.mu.Unlock()

	close(f.done)
}

func (f *InputForwarder) Done() <-chan struct{} {
	return f.done
}

func (f *InputForwarder) Wait() error {
	<-f.done

	f.mu.RLock()
	defer f.mu.RUnlock()

	return f.err
}

func (f *InputForwarder) Stop() error {
	f.stopOnce.Do(func() {
		select {
		case <-f.done:
			f.stopErr = f.reader.Close()
			return
		default:
		}

		if !f.reader.Cancel() {
			f.stopErr = ErrInputNotInterruptible
			return
		}

		f.stopErr = errors.Join(
			f.Wait(),
			f.reader.Close(),
		)
	})

	return f.stopErr
}
