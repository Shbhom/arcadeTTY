package process

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/shubhom/arcadeTTY/internal/resources"
)

type testResourceController struct{}

var _ resources.Controller = (*testResourceController)(nil)

func (c *testResourceController) Create(
	ctx context.Context,
	id string,
	limits resources.Limits,
) (resources.Group, error) {
	return resources.NewDevelopmentController().
		Create(ctx, id, limits)
}

func TestNewManagerDefaultController(t *testing.T) {
	manager := NewManager()

	if manager.controller == nil {
		t.Fatal("default resource controller is missing")
	}

	if manager.Count() != 0 {
		t.Fatal("new manager should be empty")
	}

	group, err := manager.controller.Create(
		context.Background(),
		"test-game",
		resources.DefaultGameLimits(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := group.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestNewManagerWithController(t *testing.T) {
	controller := &testResourceController{}

	manager, err := NewManagerWithController(controller)
	if err != nil {
		t.Fatal(err)
	}

	if manager.controller != controller {
		t.Fatal("injected controller was not retained")
	}

	if manager.Count() != 0 {
		t.Fatal("new manager should be empty")
	}

	if manager.closed {
		t.Fatal("new manager should accept processes")
	}
}

func TestNewManagerRejectsNilController(t *testing.T) {
	manager, err := NewManagerWithController(nil)

	if err == nil {
		t.Fatal("expected nil controller rejection")
	}

	if manager != nil {
		t.Fatal("invalid constructor returned a manager")
	}
}

type managerResourceGroups map[string]*recordingResourceGroup

func (c managerResourceGroups) Create(
	ctx context.Context,
	id string,
	limits resources.Limits,
) (resources.Group, error) {
	group, ok := c[id]
	if !ok {
		return nil, errors.New("unexpected resource group ID")
	}

	return group, nil
}

func TestManagerResourceShutdownErrorPropagation(t *testing.T) {
	firstErr := errors.New("first resource cleanup failed")
	secondErr := errors.New("second resource cleanup failed")

	groups := managerResourceGroups{
		"game-1": &recordingResourceGroup{
			closeErr: firstErr,
		},
		"game-2": &recordingResourceGroup{
			closeErr: secondErr,
		},
		"game-3": &recordingResourceGroup{},
	}

	m, err := NewManagerWithController(groups)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	for _, id := range []string{
		"game-1",
		"game-2",
		"game-3",
	} {
		p, err := m.Start(ctx, Config{
			ID:     id,
			Binary: "/bin/sh",
			Args:   []string{"-c", "exit 0"},
		})
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			groups[id].closeErr = nil
			_ = p.RetryCleanup()
		})

		if _, err := p.WaitContext(ctx); err != nil {
			t.Fatal(err)
		}
	}

	err = m.Shutdown(ctx)

	if !errors.Is(err, firstErr) {
		t.Fatalf("first cleanup error missing: %v", err)
	}

	if !errors.Is(err, secondErr) {
		t.Fatalf("second cleanup error missing: %v", err)
	}

	if m.Count() != 2 {
		t.Fatalf(
			"expected two retained processes, got %d",
			m.Count(),
		)
	}

	for _, id := range []string{"game-1", "game-2"} {
		if _, exists := m.Get(id); !exists {
			t.Fatalf("failed process %s was deregistered", id)
		}
	}

	if _, exists := m.Get("game-3"); exists {
		t.Fatal("successfully cleaned process was retained")
	}

	// Recover the failed resource groups.
	for _, id := range []string{"game-1", "game-2"} {
		groups[id].closeErr = nil

		if err := m.RetryCleanup(id); err != nil {
			t.Fatal(err)
		}
	}

	if m.Count() != 0 {
		t.Fatal("registry not empty after recovery")
	}

	if err := m.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestManagerResourceConcurrentRetry(t *testing.T) {
	expectedErr := errors.New("resource cleanup failed")

	group := &recordingResourceGroup{
		closeErr: expectedErr,
	}

	m, err := NewManagerWithController(
		&recordingResourceController{
			group: group,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		5*time.Second,
	)
	defer cancel()

	p, err := m.Start(ctx, Config{
		ID:     "concurrent-retry",
		Binary: "/bin/sh",
		Args:   []string{"-c", "exit 0"},
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		group.closeErr = nil
		_ = p.RetryCleanup()
	})

	if _, err := p.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}

	if err := p.Close(); !errors.Is(err, expectedErr) {
		t.Fatalf("unexpected cleanup result: %v", err)
	}

	group.closeErr = nil

	const workers = 20

	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)

		go func(i int) {
			defer wg.Done()

			var err error

			if i%2 == 0 {
				err = p.RetryCleanup()
			} else {
				err = m.RetryCleanup("concurrent-retry")
			}

			if errors.Is(err, ErrProcessNotFound) {
				select {
				case <-p.CleanupSucceeded():
					return
				default:
					t.Error("process disappeared before cleanup")
					return
				}
			}

			if err != nil {
				t.Errorf("cleanup retry failed: %v", err)
			}
		}(i)
	}

	wg.Wait()

	waitForEmpty(t, m)

	if group.killCalls != 1 {
		t.Errorf("unexpected kill count: %d", group.killCalls)
	}

	if group.closeCalls != 2 {
		t.Errorf("unexpected close count: %d", group.closeCalls)
	}
}
