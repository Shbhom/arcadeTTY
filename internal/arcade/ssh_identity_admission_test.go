package arcade

import (
	"errors"
	"testing"
)

func TestSSHIdentityAdmission(t *testing.T) {
	gate, err := newSSHIdentityGate(1, 4)
	if err != nil {
		t.Fatal(err)
	}

	first, err := gate.Acquire("identity-one")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := gate.Acquire("identity-one"); !errors.Is(
		err,
		errSSHIdentityLimit,
	) {
		t.Fatalf("duplicate identity accepted: %v", err)
	}

	second, err := gate.Acquire("identity-two")
	if err != nil {
		t.Fatal(err)
	}

	if gate.Count() != 2 {
		t.Fatal("unexpected identity ownership count")
	}

	first()
	first()

	reconnected, err := gate.Acquire("identity-one")
	if err != nil {
		t.Fatal("released identity could not reconnect")
	}

	if gate.Count() != 2 {
		t.Fatal("duplicate release corrupted ownership")
	}

	second()
	reconnected()

	if gate.Count() != 0 || len(gate.active) != 0 {
		t.Fatal("identity registry not empty")
	}
}

func TestSSHIdentityAdmissionConcurrent(t *testing.T) {
	gate, err := newSSHIdentityGate(1, 64)
	if err != nil {
		t.Fatal(err)
	}

	const attempts = 100

	start := make(chan struct{})
	results := make(chan func(), attempts)

	for i := 0; i < attempts; i++ {
		go func() {
			<-start

			release, err := gate.Acquire("same-identity")
			if err != nil {
				results <- nil
				return
			}

			results <- release
		}()
	}

	close(start)

	var owners []func()

	for i := 0; i < attempts; i++ {
		if release := <-results; release != nil {
			owners = append(owners, release)
		}
	}

	if len(owners) != 1 {
		t.Fatalf(
			"expected one owner, got %d",
			len(owners),
		)
	}

	owners[0]()

	if gate.Count() != 0 {
		t.Fatal("identity ownership leaked")
	}
}

func TestSSHIdentityAdmissionCapacity(t *testing.T) {
	gate, err := newSSHIdentityGate(1, 2)
	if err != nil {
		t.Fatal(err)
	}

	first, err := gate.Acquire("identity-one")
	if err != nil {
		t.Fatal(err)
	}
	defer first()

	second, err := gate.Acquire("identity-two")
	if err != nil {
		t.Fatal(err)
	}
	defer second()

	if _, err := gate.Acquire("identity-three"); !errors.Is(
		err,
		errSSHIdentityCapacity,
	) {
		t.Fatalf("identity capacity exceeded: %v", err)
	}

	first()

	third, err := gate.Acquire("identity-three")
	if err != nil {
		t.Fatal(err)
	}
	defer third()
}

func TestSSHIdentityAdmissionShutdown(t *testing.T) {
	gate, err := newSSHIdentityGate(1, 4)
	if err != nil {
		t.Fatal(err)
	}

	release, err := gate.Acquire("existing-player")
	if err != nil {
		t.Fatal(err)
	}

	gate.CloseAdmission()

	if _, err := gate.Acquire("new-player"); !errors.Is(
		err,
		errSSHIdentityClosed,
	) {
		t.Fatalf("admission remained open: %v", err)
	}

	if gate.Count() != 1 {
		t.Fatal("existing ownership lost during shutdown")
	}

	release()

	if gate.Count() != 0 {
		t.Fatal("identity ownership leaked after shutdown")
	}
}
