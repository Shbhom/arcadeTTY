package arcade

import (
	"net"
	"testing"
	"time"
)

func testSSHConnectionLimits() sshConnectionLimits {
	return sshConnectionLimits{
		GlobalRate:  100,
		GlobalBurst: 100,
		SourceRate:  2,
		SourceBurst: 8,
		SourceLimit: 2,
		MaxSources:  16,
		EntryTTL:    5 * time.Minute,
	}
}

func testSSHSource(ip string) net.Addr {
	return &net.TCPAddr{
		IP:   net.ParseIP(ip),
		Port: 12345,
	}
}

func TestSSHSourceConnectionLimit(t *testing.T) {
	now := time.Now()

	guard, err := newSSHConnectionGuard(
		testSSHConnectionLimits(),
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}

	source := testSSHSource("192.0.2.10")

	first, ok := guard.Acquire(source)
	if !ok {
		t.Fatal("first connection rejected")
	}

	second, ok := guard.Acquire(source)
	if !ok {
		t.Fatal("second connection rejected")
	}

	if _, ok := guard.Acquire(source); ok {
		t.Fatal("source connection limit exceeded")
	}

	first()
	first()

	third, ok := guard.Acquire(source)
	if !ok {
		t.Fatal("released capacity was not reused")
	}

	if _, ok := guard.Acquire(source); ok {
		t.Fatal("duplicate release created additional capacity")
	}

	other, ok := guard.Acquire(
		testSSHSource("192.0.2.20"),
	)
	if !ok {
		t.Fatal("independent source affected")
	}

	second()
	third()
	other()
}

func TestSSHSourceRateLimit(t *testing.T) {
	now := time.Now()

	config := testSSHConnectionLimits()
	config.SourceBurst = 2

	guard, err := newSSHConnectionGuard(
		config,
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}

	source := testSSHSource("192.0.2.10")

	for i := 0; i < 2; i++ {
		release, ok := guard.Acquire(source)
		if !ok {
			t.Fatal("initial burst rejected")
		}

		release()
	}

	if _, ok := guard.Acquire(source); ok {
		t.Fatal("source rate limit exceeded")
	}

	now = now.Add(500 * time.Millisecond)

	release, ok := guard.Acquire(source)
	if !ok {
		t.Fatal("replenished token not available")
	}
	release()

	if _, ok := guard.Acquire(source); ok {
		t.Fatal("unexpected extra token")
	}
}

func TestSSHGlobalRateLimit(t *testing.T) {
	now := time.Now()

	config := testSSHConnectionLimits()
	config.GlobalRate = 1
	config.GlobalBurst = 2

	guard, err := newSSHConnectionGuard(
		config,
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, ip := range []string{
		"192.0.2.10",
		"192.0.2.20",
	} {
		release, ok := guard.Acquire(testSSHSource(ip))
		if !ok {
			t.Fatal("global burst rejected")
		}

		release()
	}

	third := testSSHSource("192.0.2.30")

	if _, ok := guard.Acquire(third); ok {
		t.Fatal("global rate limit exceeded")
	}

	now = now.Add(time.Second)

	release, ok := guard.Acquire(third)
	if !ok {
		t.Fatal("global rate capacity did not recover")
	}

	release()
}

func TestSSHSourceNormalization(t *testing.T) {
	tests := []struct {
		first  string
		second string
		equal  bool
	}{
		{
			"192.0.2.10",
			"::ffff:192.0.2.10",
			true,
		},
		{
			"192.0.2.10",
			"192.0.2.11",
			false,
		},
		{
			"2001:db8:1:2::1",
			"2001:db8:1:2::99",
			true,
		},
		{
			"2001:db8:1:2::1",
			"2001:db8:1:3::1",
			false,
		},
	}

	for _, tt := range tests {
		first, ok := sshSourceKey(testSSHSource(tt.first))
		if !ok {
			t.Fatal("invalid first address")
		}

		second, ok := sshSourceKey(testSSHSource(tt.second))
		if !ok {
			t.Fatal("invalid second address")
		}

		if (first == second) != tt.equal {
			t.Fatalf(
				"unexpected normalization: %s and %s",
				first,
				second,
			)
		}
	}
}

func TestSSHSourceRegistryBound(t *testing.T) {
	now := time.Now()

	config := testSSHConnectionLimits()
	config.MaxSources = 2

	guard, err := newSSHConnectionGuard(
		config,
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}

	first := testSSHSource("192.0.2.10")
	second := testSSHSource("192.0.2.20")
	third := testSSHSource("192.0.2.30")

	releaseFirst, ok := guard.Acquire(first)
	if !ok {
		t.Fatal("first source rejected")
	}
	releaseFirst()

	releaseSecond, ok := guard.Acquire(second)
	if !ok {
		t.Fatal("second source rejected")
	}
	defer releaseSecond()

	if _, ok := guard.Acquire(third); ok {
		t.Fatal("source registry capacity exceeded")
	}

	now = now.Add(6 * time.Minute)

	releaseThird, ok := guard.Acquire(third)
	if !ok {
		t.Fatal("expired source capacity not recovered")
	}
	defer releaseThird()

	firstKey, _ := sshSourceKey(first)
	secondKey, _ := sshSourceKey(second)

	if _, exists := guard.sources[firstKey]; exists {
		t.Fatal("inactive entry was not removed")
	}

	if _, exists := guard.sources[secondKey]; !exists {
		t.Fatal("active source was incorrectly removed")
	}

	if len(guard.sources) != 2 {
		t.Fatal("unexpected registry size")
	}
}
