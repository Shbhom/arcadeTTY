package arcade

import (
	"fmt"
	"net"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type sshConnectionLimits struct {
	GlobalRate  int
	GlobalBurst int
	SourceRate  int
	SourceBurst int
	SourceLimit int
	MaxSources  int
	EntryTTL    time.Duration
}

type sshSourceState struct {
	bucket   *rate.Limiter
	active   int
	lastUsed time.Time
}

type sshConnectionGuard struct {
	mu sync.Mutex

	config sshConnectionLimits
	global *rate.Limiter

	sources   map[netip.Prefix]*sshSourceState
	lastSweep time.Time

	now func() time.Time
}

func newSSHConnectionGuard(
	config sshConnectionLimits,
	now func() time.Time,
) (*sshConnectionGuard, error) {
	if config.GlobalRate <= 0 ||
		config.GlobalBurst <= 0 ||
		config.SourceRate <= 0 ||
		config.SourceBurst <= 0 ||
		config.SourceLimit <= 0 ||
		config.MaxSources <= 0 ||
		config.EntryTTL <= 0 {
		return nil, fmt.Errorf("invalid SSH connection limits")
	}

	if now == nil {
		now = time.Now
	}

	return &sshConnectionGuard{
		config: config,
		global: rate.NewLimiter(
			rate.Limit(config.GlobalRate),
			config.GlobalBurst,
		),
		sources: make(map[netip.Prefix]*sshSourceState),
		now:     now,
	}, nil
}

// IPv4 addresses are grouped individually.
// IPv6 addresses are grouped by /64.
func sshSourceKey(addr net.Addr) (netip.Prefix, bool) {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || tcp == nil {
		return netip.Prefix{}, false
	}

	ip, ok := netip.AddrFromSlice(tcp.IP)
	if !ok {
		return netip.Prefix{}, false
	}

	ip = ip.Unmap()

	if ip.Is4() {
		return netip.PrefixFrom(ip, 32), true
	}

	return netip.PrefixFrom(ip, 64).Masked(), true
}

func (g *sshConnectionGuard) Acquire(
	addr net.Addr,
) (func(), bool) {
	key, ok := sshSourceKey(addr)
	if !ok {
		return nil, false
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now()

	// Avoid creating source entries when global rate
	// capacity has already been exhausted.
	if g.global.TokensAt(now) < 1 {
		return nil, false
	}

	g.sweep(now)

	source, exists := g.sources[key]

	if !exists {
		if len(g.sources) >= g.config.MaxSources {
			return nil, false
		}

		source = &sshSourceState{
			bucket: rate.NewLimiter(
				rate.Limit(g.config.SourceRate),
				g.config.SourceBurst,
			),
			lastUsed: now,
		}

		g.sources[key] = source
	}

	if source.active >= g.config.SourceLimit {
		return nil, false
	}

	if !source.bucket.AllowN(now, 1) {
		return nil, false
	}

	if !g.global.AllowN(now, 1) {
		return nil, false
	}

	source.active++
	source.lastUsed = now

	var once sync.Once

	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()

			source.active--
		})
	}, true
}

// sweep is called with the guard mutex held.
//
// Only inactive entries with fully replenished token
// buckets can be removed.
func (g *sshConnectionGuard) sweep(now time.Time) {
	if now.Sub(g.lastSweep) < time.Minute {
		return
	}

	g.lastSweep = now

	for key, source := range g.sources {
		if source.active != 0 {
			continue
		}

		if now.Sub(source.lastUsed) < g.config.EntryTTL {
			continue
		}

		if source.bucket.TokensAt(now) <
			float64(g.config.SourceBurst) {
			continue
		}

		delete(g.sources, key)
	}
}

func configuredSSHConnectionGuard(
	maxConnections int,
) (*sshConnectionGuard, error) {
	config := sshConnectionLimits{
		MaxSources: 4096,
		EntryTTL:   5 * time.Minute,
	}

	settings := []struct {
		name     string
		fallback int
		target   *int
	}{
		{
			"ARCADE_CONNECTION_RATE",
			20,
			&config.GlobalRate,
		},
		{
			"ARCADE_CONNECTION_BURST",
			64,
			&config.GlobalBurst,
		},
		{
			"ARCADE_SOURCE_RATE",
			2,
			&config.SourceRate,
		},
		{
			"ARCADE_SOURCE_BURST",
			8,
			&config.SourceBurst,
		},
		{
			"ARCADE_SOURCE_CONNECTION_LIMIT",
			min(8, maxConnections),
			&config.SourceLimit,
		},
	}

	for _, setting := range settings {
		value, err := admissionInt(
			setting.name,
			setting.fallback,
			1,
		)
		if err != nil {
			return nil, err
		}

		*setting.target = value
	}

	if config.SourceLimit > maxConnections {
		return nil, fmt.Errorf(
			"source connection limit exceeds global connection limit",
		)
	}

	return newSSHConnectionGuard(config, nil)
}
