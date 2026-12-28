package arcade

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	dbstore "github.com/shubhom/arcadeTTY/internal/store"
	"github.com/shubhom/arcadeTTY/internal/tui"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"charm.land/wish/v2"
	"charm.land/wish/v2/activeterm"
	"charm.land/wish/v2/bubbletea"
	"charm.land/wish/v2/logging"
	"github.com/shubhom/arcadeTTY/internal/lifecycle"
	"github.com/shubhom/arcadeTTY/internal/process"
	"github.com/shubhom/arcadeTTY/internal/resources"
	"github.com/shubhom/arcadeTTY/internal/sandbox"
	"github.com/shubhom/arcadeTTY/internal/workspace"
	gossh "golang.org/x/crypto/ssh"
)

var (
	gameProcessManager  *process.Manager
	gameSandboxLauncher sandbox.Launcher

	appLifecycle     = lifecycle.New()
	sessionLifecycle = lifecycle.New()
)

func Run() error {
	return run()
}

func run() error {
	addr := env("ARCADE_ADDR", ":22")
	dbPath := env("ARCADE_DB", "arcade.db")
	hostKeyPath := env(
		"ARCADE_HOST_KEY",
		".ssh/arcade_ed25519",
	)

	gameTimeout, err := configuredGameExecutionTimeout()
	if err != nil {
		return err
	}

	sessionTimeout, err := configuredSessionLifetime()
	if err != nil {
		return err
	}

	admissions, err := newAdmissionState()
	if err != nil {
		return fmt.Errorf(
			"initialize admission control: %w",
			err,
		)
	}

	defer admissions.closeAdmission()

	maxConnections, err := admissionInt(
		"ARCADE_MAX_CONNECTIONS",
		64,
		1,
	)
	if err != nil {
		return err
	}

	sessionLimits := admissions.sessions.Snapshot()

	if maxConnections <= sessionLimits.Limit ||
		maxConnections-sessionLimits.Limit <= sessionLimits.MaxWaiting {
		return fmt.Errorf(
			"maximum TCP connections must exceed active and waiting session capacity",
		)
	}

	maxSessionsPerUser, err := admissionInt(
		"ARCADE_MAX_SESSIONS_PER_USER",
		1,
		1,
	)
	if err != nil {
		return err
	}

	identities, err := newSSHIdentityGate(
		maxSessionsPerUser,
		maxConnections,
	)
	if err != nil {
		return fmt.Errorf(
			"initialize identity admission: %w",
			err,
		)
	}

	defer identities.CloseAdmission()

	log.Printf(
		"[admission] max_sessions_per_user=%d",
		maxSessionsPerUser,
	)

	launcher, err := newGameSandboxLauncher(
		sandbox.NewLauncher,
	)
	if err != nil {
		return err
	}

	if err := workspace.ValidateStorage(); err != nil {
		return fmt.Errorf(
			"initialize workspace storage: %w",
			err,
		)
	}

	if err := os.MkdirAll(
		filepath.Dir(hostKeyPath),
		0o700,
	); err != nil {
		return fmt.Errorf("host key directory: %w", err)
	}

	store, err := dbstore.OpenStore(dbPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer store.Close()

	manager, err := newGameProcessManager(
		resources.NewController,
	)
	if err != nil {
		return err
	}

	gameProcessManager = manager
	gameSandboxLauncher = launcher

	mode := env("ARCADE_ENV", "development")

	log.Printf("[resources] environment=%s", mode)

	if mode == "development" {
		log.Println(
			"[resources] WARNING: OS resource limits are disabled",
		)
	}

	log.Println("[resources] automatic cleanup recovery enabled")

	log.Printf("[sandbox] environment=%s", mode)

	if mode == "development" {
		log.Println(
			"[sandbox] WARNING: game sandboxing is disabled",
		)
	} else {
		log.Println(
			"[sandbox] Bubblewrap launcher initialized",
		)
	}

	if mode == "production" {
		log.Printf(
			"[workspace] bounded storage initialized: %s",
			workspace.ProductionRoot,
		)
	} else {
		log.Println(
			"[workspace] development temporary storage enabled",
		)
	}

	log.Printf(
		"[admission] sessions=%d games=%d waiting_sessions=%d queue_timeout=%s",
		admissions.sessions.Snapshot().Limit,
		admissions.games.Snapshot().Limit,
		admissions.sessions.Snapshot().MaxWaiting,
		admissions.waitTimeout,
	)

	log.Printf("[games] max_execution_duration=%s", gameTimeout)
	log.Printf("[session] max_lifetime=%s", sessionTimeout)

	server, err := wish.NewServer(
		wish.WithAddress(addr),
		wish.WithHostKeyPath(hostKeyPath),
		arcadeSSHPolicy,
		ssh.AllocatePty(),
		wish.WithMiddleware(
			managedTeaMiddleware(
				teaHandler(store, admissions, gameTimeout),
				sessionTimeout,
			),
			sessionAdmissionMiddleware(
				admissions.sessions,
				admissions.waitTimeout,
			),
			activeterm.Middleware(),
			logging.Middleware(),
			identityAdmissionMiddleware(identities),
		),
	)
	if err != nil {
		return fmt.Errorf("create SSH server: %w", err)
	}

	signalCtx, stopSignals := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stopSignals()

	rawListener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("create SSH listener: %w", err)
	}
	defer rawListener.Close()

	listener, err := newLimitedListener(
		rawListener,
		maxConnections,
	)
	if err != nil {
		return fmt.Errorf("initialize connection limits: %w", err)
	}

	defer listener.CloseConnections()
	defer listener.Close()

	log.Printf(
		"[ssh] max_connections=%d handshake_timeout=%s",
		maxConnections,
		server.HandshakeTimeout,
	)

	guard, err := configuredSSHConnectionGuard(
		maxConnections,
	)
	if err != nil {
		return fmt.Errorf(
			"initialize SSH connection guard: %w",
			err,
		)
	}

	listener.guard = guard

	log.Printf(
		"[ssh] global_rate=%d/s global_burst=%d "+
			"source_rate=%d/s source_burst=%d "+
			"source_connections=%d max_sources=%d",
		guard.config.GlobalRate,
		guard.config.GlobalBurst,
		guard.config.SourceRate,
		guard.config.SourceBurst,
		guard.config.SourceLimit,
		guard.config.MaxSources,
	)

	serveDone := make(chan error, 1)

	log.Printf(
		"[server] starting SSH server on %s",
		listener.Addr(),
	)

	go func() {
		serveDone <- server.Serve(listener)
	}()

	var serveErr error
	var listenerErr error
	var serveFinished bool

	select {
	case <-signalCtx.Done():
		log.Println("[server] shutdown signal received")
		stopSignals()

	case err := <-serveDone:
		serveFinished = true

		if err != nil &&
			!errors.Is(err, ssh.ErrServerClosed) {
			serveErr = fmt.Errorf("SSH listener: %w", err)
		}
	}

	// Prevent new admissions before closing the listener.
	// Reject queued requests before closing lifecycle admission.
	identities.CloseAdmission()

	sessionLifecycle.CloseAdmission()
	appLifecycle.CloseAdmission()

	if err := listener.Close(); err != nil &&
		!errors.Is(err, net.ErrClosed) {
		listenerErr = fmt.Errorf("close SSH listener: %w", err)
	}

	// Ensure the serving goroutine has returned before
	// initiating SSH server shutdown.
	if !serveFinished {
		err := <-serveDone

		if err != nil &&
			!errors.Is(err, ssh.ErrServerClosed) &&
			!errors.Is(err, net.ErrClosed) {
			serveErr = fmt.Errorf("SSH listener: %w", err)
		}
	}

	// The listener and serving goroutine have already stopped.
	// Pending connections must not delay graceful shutdown.
	listener.ClosePendingConnections()

	shutdownErr := shutdownServer(server)

	return errors.Join(
		serveErr,
		listenerErr,
		shutdownErr,
	)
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
// publicKeyAuth intentionally permits open registration.
// SSH verifies possession of the corresponding private key.
func publicKeyAuth(
	_ ssh.Context,
	key ssh.PublicKey,
) bool {
	return key != nil
}

func teaHandler(
	store *dbstore.Store,
	admissions *admissionState,
	gameTimeout time.Duration,
) managedTeaHandler {
	return func(
		ctx context.Context,
		sess ssh.Session,
	) (tea.Model, []tea.ProgramOption) {

		launch := func(
			user dbstore.User,
			slug, gameName string,
		) (*tui.GameRequest, error) {
			return launchGame(
				ctx,
				sess,
				store,
				user,
				slug,
				gameName,
				admissions.games,
				admissions.waitTimeout,
				gameTimeout,
			)
		}
		// Temporary debug logging for native PTY verification.
		terminal, _, accepted := sess.Pty()

		fmt.Printf(
			"[PTY] accepted=%t emulated=%t term=%s size=%dx%d\n",
			accepted,
			sess.EmulatedPty(),
			terminal.Term,
			terminal.Window.Width,
			terminal.Window.Height,
		)

		pk := sess.PublicKey()

		if pk == nil {
			return tui.NewError("Could not identify SSH public key."),
				bubbletea.MakeOptions(sess)
		}

		fingerprint := gossh.FingerprintSHA256(pk)

		authorizedKey := strings.TrimSpace(
			string(gossh.MarshalAuthorizedKey(pk)),
		)

		if fingerprint == "" || authorizedKey == "" {
			return tui.NewError("Could not identify SSH public key."),
				bubbletea.MakeOptions(sess)
		}

		user, err := store.UserByFingerprint(ctx, fingerprint)
		if err != nil {
			log.Printf("[store] user lookup failed: %q", err.Error())
			return tui.NewError("Could not load your account. Please reconnect."),
				bubbletea.MakeOptions(sess)
		}

		if user == nil {
			return tui.NewOnboarding(
				store,
				fingerprint,
				authorizedKey,
				launch,
			), bubbletea.MakeOptions(sess)
		}

		return tui.NewMenu(store, user, launch),
			bubbletea.MakeOptions(sess)
	}
}

func newGameProcessManager(
	newController func() (resources.Controller, error),
) (*process.Manager, error) {
	controller, err := newController()
	if err != nil {
		return nil, fmt.Errorf(
			"initialize game resources: %w",
			err,
		)
	}

	return process.NewManagerWithAutomaticRecovery(
		controller,
	)
}
