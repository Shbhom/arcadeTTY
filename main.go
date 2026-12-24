package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"charm.land/wish/v2"
	"charm.land/wish/v2/activeterm"
	"charm.land/wish/v2/bubbletea"
	"charm.land/wish/v2/logging"
	gossh "golang.org/x/crypto/ssh"
)

const (
	fingerprintKey   = "arcade-pubkey-fingerprint"
	authorizedKeyKey = "arcade-pubkey-authorized"
)

func main() {
	addr := env("ARCADE_ADDR", ":22")
	dbPath := env("ARCADE_DB", "arcade.db")
	hostKeyPath := env("ARCADE_HOST_KEY", ".ssh/arcade_ed25519")

	// Wish can generate the host key if missing, but the parent
	// directory must exist.
	if err := os.MkdirAll(filepath.Dir(hostKeyPath), 0o700); err != nil {
		log.Fatalf("host key directory: %v", err)
	}

	store, err := OpenStore(dbPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer store.Close()

	server, err := wish.NewServer(
		wish.WithAddress(addr),
		wish.WithHostKeyPath(hostKeyPath),

		// Password auth is not configured. Only public-key auth is allowed.
		wish.WithPublicKeyAuth(publicKeyAuth),

		// Middleware order:
		// last one executes first, so logging -> activeterm -> Bubble Tea.
		wish.WithMiddleware(
			bubbletea.Middleware(teaHandler(store)),
			activeterm.Middleware(),
			logging.Middleware(),
		),
	)
	if err != nil {
		log.Fatalf("create server: %v", err)
	}

	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-done
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()

	log.Printf("arcade ssh server listening on %s", addr)

	if err := server.ListenAndServe(); err != nil &&
		!errors.Is(err, ssh.ErrServerClosed) {
		log.Fatal(err)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// publicKeyAuth accepts any valid SSH public key.
//
// This is intentionally open registration. If you later want invite-only
// access, check the fingerprint against SQLite here and return false for
// unknown keys. That would disable self-registration.
func publicKeyAuth(ctx ssh.Context, key ssh.PublicKey) bool {
	if key == nil {
		return false
	}

	ctx.SetValue(fingerprintKey, gossh.FingerprintSHA256(key))
	ctx.SetValue(
		authorizedKeyKey,
		strings.TrimSpace(string(gossh.MarshalAuthorizedKey(key))),
	)
	return true
}

func teaHandler(store *Store) bubbletea.Handler {
	return func(sess ssh.Session) (tea.Model, []tea.ProgramOption) {
		fingerprint, _ := sess.Context().Value(fingerprintKey).(string)
		authorizedKey, _ := sess.Context().Value(authorizedKeyKey).(string)

		// Fallback if context values are missing.
		if pk := sess.PublicKey(); pk != nil {
			if fingerprint == "" {
				fingerprint = gossh.FingerprintSHA256(pk)
			}
			if authorizedKey == "" {
				authorizedKey = strings.TrimSpace(
					string(gossh.MarshalAuthorizedKey(pk)),
				)
			}
		}

		if fingerprint == "" || authorizedKey == "" {
			return errorModel{msg: "Could not identify SSH public key."},
				bubbletea.MakeOptions(sess)
		}

		user, err := store.UserByFingerprint(context.Background(), fingerprint)
		if err != nil {
			return errorModel{msg: "Database error: " + err.Error()},
				bubbletea.MakeOptions(sess)
		}

		if user == nil {
			// New key: ask for a display username.
			return newOnboardingModel(store, fingerprint, authorizedKey, sess),
				bubbletea.MakeOptions(sess)
		}

		// Existing key: go straight to the game menu.
		return newMenuModel(store, user, sess), bubbletea.MakeOptions(sess)
	}
}
