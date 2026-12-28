package arcade

import (
	"errors"
	"sync"

	"charm.land/ssh"
	"charm.land/wish/v2"
	gossh "golang.org/x/crypto/ssh"
)

var (
	errSSHIdentityClosed = errors.New(
		"identity admission closed",
	)

	errSSHIdentityLimit = errors.New(
		"identity session limit reached",
	)

	errSSHIdentityCapacity = errors.New(
		"identity admission capacity reached",
	)
)

type sshIdentityGate struct {
	mu sync.Mutex

	limit    int
	capacity int
	total    int
	closed   bool

	active map[string]int
}

func newSSHIdentityGate(
	limit, capacity int,
) (*sshIdentityGate, error) {
	if limit <= 0 ||
		capacity <= 0 ||
		limit > capacity {
		return nil, errors.New(
			"invalid identity admission limits",
		)
	}

	return &sshIdentityGate{
		limit:    limit,
		capacity: capacity,
		active:   make(map[string]int),
	}, nil
}

func (g *sshIdentityGate) Acquire(
	fingerprint string,
) (func(), error) {
	if fingerprint == "" {
		return nil, errors.New(
			"SSH identity is required",
		)
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if g.closed {
		return nil, errSSHIdentityClosed
	}

	if g.active[fingerprint] >= g.limit {
		return nil, errSSHIdentityLimit
	}

	if g.total >= g.capacity {
		return nil, errSSHIdentityCapacity
	}

	g.active[fingerprint]++
	g.total++

	var once sync.Once

	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()

			g.active[fingerprint]--
			g.total--

			if g.active[fingerprint] == 0 {
				delete(g.active, fingerprint)
			}
		})
	}, nil
}

func (g *sshIdentityGate) Count() int {
	g.mu.Lock()
	defer g.mu.Unlock()

	return g.total
}

func (g *sshIdentityGate) CloseAdmission() {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.closed = true
}

func identityAdmissionMiddleware(
	gate *sshIdentityGate,
) wish.Middleware {
	return func(next ssh.Handler) ssh.Handler {
		return func(sess ssh.Session) {
			if sess.Context().Err() != nil {
				return
			}

			key := sess.PublicKey()
			if key == nil {
				wish.Fatalln(
					sess,
					"Could not identify SSH public key.",
				)
				return
			}

			fingerprint := gossh.FingerprintSHA256(key)

			release, err := gate.Acquire(fingerprint)
			if err != nil {
				switch {
				case errors.Is(err, errSSHIdentityClosed):
					wish.Fatalln(
						sess,
						"ArcadeTTY is shutting down.",
					)

				case errors.Is(err, errSSHIdentityLimit):
					wish.Fatalln(
						sess,
						"You have reached your ArcadeTTY session limit. Close your existing session and try again.",
					)

				default:
					wish.Fatalln(
						sess,
						"ArcadeTTY is currently at capacity.",
					)
				}

				return
			}

			defer release()

			if sess.Context().Err() != nil {
				return
			}

			next(sess)
		}
	}
}
