// gb-server is the Galactic Bloodshed game server (Go port).
//
// Configuration comes from defaults, an optional JSON file (-config or
// GB_CONFIG) and the environment (GB_ADDR, GB_ADMIN_ADDR, GB_DB_PATH,
// GB_JWT_SECRET, GB_ADMIN_TOKEN, ...; see internal/config/env.go). The
// server refuses to start with a missing or placeholder JWT secret or admin
// token, validates the configuration before opening the database, never
// regenerates an existing universe, and shuts down in an orderly sequence
// on SIGINT or SIGTERM.
//
// Exit status:
//
//	0 orderly shutdown after a signal, state flushed
//	1 configuration or startup error, including a listener that cannot bind
//	  (nothing was served)
//	2 shutdown completed while the engine was HALTED: in-memory state was
//	  discarded, not flushed; the store holds a complete commit, the one
//	  named by the halt reason (previous commit after a confirmed aborted
//	  turn, new commit after a committed turn whose notifications failed,
//	  or the one commit_seq shows after an uncertain outcome; ADR-0009)
//	3 shutdown timed out while a turn was running; the turn may still
//	  commit after the exit: the store will hold either the previous commit
//	  or the completed one, never a mixture (commit_seq tells which)
//	4 the shutdown commit failed (store at the previous commit), its
//	  outcome is uncertain (check commit_seq), or the database close failed
//	5 a listener failed while serving (for example a missing TLS
//	  certificate or key); the shutdown sequence still ran and its own
//	  result is logged as shutdown_exit_code, but the process exits 5
//	6 forced exit: a second SIGINT/SIGTERM arrived during shutdown; the
//	  process exits at once without waiting for the actor or closing the
//	  store; the store keeps its last complete commit and anything
//	  uncommitted in memory is lost
//
// Codes 5 and 6 take precedence over the shutdown result: cleanup never
// turns a failure into a success (GB1-05).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/phreddrick/GB/go/internal/admin"
	"github.com/phreddrick/GB/go/internal/browseraccount"
	"github.com/phreddrick/GB/go/internal/config"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/game"
	gbnet "github.com/phreddrick/GB/go/internal/net"
	"github.com/phreddrick/GB/go/internal/operatorenroll"
	"github.com/phreddrick/GB/go/internal/platform/logging"
	"github.com/phreddrick/GB/go/internal/platform/metrics"
)

const (
	exitOK             = 0
	exitConfig         = 1
	exitHaltedNoFlush  = 2
	exitShutdownTimout = 3
	exitFlushError     = 4
	exitListenerFailed = 5
	exitForced         = 6
)

func main() {
	os.Exit(run())
}

func run() int {
	cfgPath := flag.String("config", "", "path to JSON config file (overrides GB_CONFIG)")
	devBrowser := flag.Bool("dev-browser", false, "enable the dedicated private gb-dev browser listener")
	flag.Parse()

	// 1. Configuration: load and validate before anything is opened.
	cfg, warnings, err := config.Load(*cfgPath, config.LookupEnv(os.LookupEnv))
	if err != nil {
		fmt.Fprintf(os.Stderr, "gb-server: %v\n", err)
		return exitConfig
	}
	logger := logging.New(os.Stdout, logging.ParseLevel(cfg.LogLevel), "gb-server")
	for _, w := range warnings {
		logger.Warn(w, slog.String("op", "config"))
	}
	logger.Info("configuration loaded", slog.String("op", "config"),
		slog.String("addr", fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)), slog.String("admin_addr", cfg.AdminAddr),
		slog.String("db_path", cfg.DBPath), slog.Int("update_minutes", cfg.DefaultUpdateMinutes),
		slog.Int("moves_per_update", cfg.MovesPerUpdate), slog.Bool("enroll_preview", cfg.EnrollPreview),
		slog.Int("shutdown_timeout_s", cfg.ShutdownTimeoutSeconds))

	var browser *gbnet.DevBrowser
	var browserListener net.Listener
	if *devBrowser {
		host := os.Getenv("GB_DEV_BROWSER_HOST")
		if os.Getenv("GB_DEV_BROWSER_NAMESPACE") != "gb-dev" || slices.Contains(cfg.WSAllowedOrigins, "https://"+host) {
			logger.Error("dev browser requires gb-dev and a separate browser hostname")
			return exitConfig
		}
		browser, err = gbnet.LoadDevBrowser(host, os.Getenv("GB_DEV_BROWSER_CLIENT_CIDR"), os.Getenv("GB_DEV_BROWSER_DIR"),
			os.Getenv("GB_DEV_BROWSER_SHA256"), os.Getenv("GB_DEV_BROWSER_SIGN_IN_SPECIES"))
		if err == nil {
			addr := os.Getenv("GB_DEV_BROWSER_ADDR")
			if addr == "" {
				logger.Error("missing dev browser listener address")
				return exitConfig
			}
			browserListener, err = net.Listen("tcp", addr)
		}
		if err != nil {
			logger.Error("invalid dev browser configuration", slog.String("err", err.Error()))
			return exitConfig
		}
		defer func() { _ = browserListener.Close() }()
	}

	var oidc *gbnet.BrowserOIDC
	if path := os.Getenv("GB_BROWSER_OIDC_FILE"); path != "" {
		if browser == nil || cfg.BrowserAccountsDB == "" {
			logger.Error("OIDC requires the private HTTPS browser and durable accounts")
			return exitConfig
		}
		data, e := operatorenroll.ReadProtected(path)
		if e == nil {
			oidc, e = gbnet.NewBrowserOIDC(context.Background(), data, os.Getenv("GB_DEV_BROWSER_HOST"))
		}
		if e != nil {
			logger.Error("invalid or unavailable private OIDC configuration")
			return exitConfig
		}
	}
	var enrollmentProvider *operatorenroll.Provider
	if cfg.EnrollmentAuthorityFile != "" {
		if cfg.AdminAddr == "" {
			logger.Error("operator enrollment requires the private admin listener")
			return exitConfig
		}
		enrollmentProvider, err = operatorenroll.Load(cfg.EnrollmentAuthorityFile)
		if err != nil {
			logger.Error("operator enrollment authority invalid or unreadable")
			return exitConfig
		}
	}
	registry := metrics.NewRegistry()

	// 2. Store and engine.
	store, err := db.Open(cfg.DBPath)
	if err != nil {
		logger.Error("open database", slog.String("op", "startup"), slog.String("db_path", cfg.DBPath), slog.String("err", err.Error()))
		return exitConfig
	}
	gameOpts := game.Options{Logger: logger, Registry: registry}
	if path := cfg.BrowserAccountsDB; path != "" {
		accounts, e := browseraccount.OpenStore(path)
		if e != nil {
			if errors.Is(e, browseraccount.ErrAccountFormat) {
				logger.Error("unsupported or incomplete private account store format; use a compatible release")
			} else {
				logger.Error("could not open private GB account store")
			}
			_ = store.Close()
			return exitConfig
		}
		defer func() { _ = accounts.Close() }()
		gameOpts.BrowserAccounts = accounts.Directory()
	}
	if path := cfg.BrowserAccountsFile; path != "" {
		data, e := operatorenroll.ReadProtected(path)
		if e == nil {
			gameOpts.BrowserAccounts, e = browseraccount.Decode(data)
		}
		if e != nil {
			logger.Error("browser account file invalid or unreadable")
			_ = store.Close()
			return exitConfig
		}
	}
	if enrollmentProvider != nil {
		if enrollmentProvider.CheckStore(store) != nil {
			logger.Error("operator authority does not match the initialized universe")
			_ = store.Close()
			return exitConfig
		}
		gameOpts.TrustedEnrollment = enrollmentProvider.Policy(store)
	}
	configureEnrollmentAcceptance(store, logger)
	if os.Getenv("GB_TEST_HOOKS") == "1" {
		// Test-only: used by the end-to-end shutdown and crash tests. Never
		// set in production configuration.
		if d, err := time.ParseDuration(os.Getenv("GB_TEST_TURN_DELAY")); err == nil && d > 0 {
			gameOpts.TestTurnDelay = d
		}
		if stage := os.Getenv("GB_TEST_CRASH_IN_COMMIT"); stage == "before-write" || stage == "after-write" {
			// Kill the process from inside the open commit transaction, at
			// the named stage, without running deferred functions: the
			// crash-consistency test for an interrupted write transaction.
			logger.Warn("TEST HOOK ACTIVE: the process exits inside the next commit transaction", slog.String("stage", stage))
			store.SetCommitFault(func(st string) error {
				if st == stage {
					os.Exit(137)
				}
				return nil
			})
		}
	}
	gameState, err := game.New(cfg, store, gameOpts)
	if err != nil {
		logger.Error("init game state", slog.String("op", "startup"), slog.String("err", err.Error()))
		_ = store.Close()
		return exitConfig
	}

	// 3. Listeners.
	srv := gbnet.New(cfg, gameState, gbnet.Options{OIDC: oidc, Logger: logger, Registry: registry, BrowserAccounts: gameOpts.BrowserAccounts})
	gameState.SetRegistry(srv.Registry())
	if _, err := srv.Listen(); err != nil {
		logger.Error("player listener", slog.String("op", "startup"), slog.String("err", err.Error()))
		_ = gameState.Stop(context.Background())
		_ = store.Close()
		return exitConfig
	}
	var adm *admin.Server
	if cfg.AdminAddr != "" {
		adm, err = admin.New(admin.Options{
			Addr: cfg.AdminAddr, Token: cfg.AdminToken, Engine: gameState, Logger: logger, Enrollment: enrollmentProvider, Accounts: gameOpts.BrowserAccounts.Store(),
			Registry: registry, Livez: srv.HandleLivez, Readyz: srv.HandleReadyz,
		})
		if err == nil {
			_, err = adm.Listen()
		}
		if err != nil {
			logger.Error("admin listener", slog.String("op", "startup"), slog.String("err", err.Error()))
			_ = gameState.Stop(context.Background())
			_ = store.Close()
			return exitConfig
		}
	} else {
		logger.Warn("admin listener disabled: updates can only run on schedule and the universe cannot be initialised through this process", slog.String("op", "startup"))
	}

	serveErr := make(chan error, 3)
	var browserHTTP *http.Server
	if browser != nil {
		browserHTTP = browser.HTTP(srv)
		go func() { serveErr <- browserHTTP.Serve(browserListener) }()
	}
	go func() { serveErr <- srv.Serve() }()
	if adm != nil {
		go func() { serveErr <- adm.Serve() }()
	}

	// 4. Wait for a signal or a listener failure. The signal channel stays
	// registered for the whole shutdown so that a second signal is handled
	// explicitly (exit 6) instead of killing the process by signal.
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	listenerFailed := false
	select {
	case sig := <-sigs:
		logger.Info("shutdown signal received", slog.String("op", "shutdown"), slog.String("signal", sig.String()))
	case err := <-serveErr:
		listenerFailed = true
		logger.Error("listener failed; shutting down", slog.String("op", "serve"), slog.String("err", fmt.Sprint(err)))
	}

	// 5. Orderly shutdown within the configured budget, unless a second
	// signal forces an immediate exit.
	done := make(chan int, 1)
	go func() { done <- shutdown(logger, cfg, srv, adm, browserHTTP, gameState, store) }()
	var code int
	select {
	case code = <-done:
	case sig := <-sigs:
		logger.Error("second signal during shutdown: forced exit without waiting for the engine or closing the store; no clean-shutdown guarantee: the store keeps its last complete commit, anything uncommitted in memory is lost",
			slog.String("op", "shutdown"), slog.String("signal", sig.String()), slog.Int("exit_code", exitForced))
		return exitForced
	}
	if listenerFailed {
		logger.Error("exiting with failure because a listener failed", slog.String("op", "shutdown"),
			slog.Int("exit_code", exitListenerFailed), slog.Int("shutdown_exit_code", code))
		return exitListenerFailed
	}
	return code
}

// shutdown runs the documented sequence: stop accepting new work, close
// sessions with 1012, stop the actor (letting a running turn finish within
// the budget), flush, close the store. Errors are reported, never hidden.
func shutdown(logger *slog.Logger, cfg *config.Config, srv *gbnet.Server, adm *admin.Server, browser *http.Server, gameState *game.State, store *db.Store) int {
	budget := time.Duration(cfg.ShutdownTimeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	start := time.Now()

	if browser != nil {
		// Cancel in-flight read requests before draining the player listener.
		if err := browser.Close(); err != nil {
			logger.Warn("dev browser shutdown", slog.String("err", err.Error()))
		}
	}

	// Player and admin listeners stop accepting; WebSocket sessions get 1012.
	if err := srv.Shutdown(ctx); err != nil {
		logger.Warn("player listener shutdown", slog.String("op", "shutdown"), slog.String("err", err.Error()))
	}
	if adm != nil {
		if err := adm.Shutdown(ctx); err != nil {
			logger.Warn("admin listener shutdown", slog.String("op", "shutdown"), slog.String("err", err.Error()))
		}
	}

	code := exitOK
	stopErr := gameState.Stop(ctx)
	switch {
	case stopErr == nil:
	case errors.Is(stopErr, engine.ErrShutdownTimeout):
		logger.Error("actor did not stop within the shutdown budget; exiting while a turn may still be running and may still commit: the store will hold either the previous or the completed commit, never a mixture; compare commit_seq at the next start",
			slog.String("op", "shutdown"), slog.Int64("budget_ms", budget.Milliseconds()))
		// Do not close the store under the actor; the OS reclaims the file lock.
		return exitShutdownTimout
	case errors.Is(stopErr, engine.ErrHaltedNotFlushed):
		logger.Error("engine was halted; in-memory state discarded, not flushed; inspect the halt reason and persistent records before recovery", slog.String("op", "shutdown"))
		code = exitHaltedNoFlush
	default:
		logger.Error("shutdown commit did not succeed", slog.String("op", "shutdown"), slog.String("err", stopErr.Error()))
		code = exitFlushError
	}

	if err := store.Close(); err != nil {
		logger.Error("database close failed", slog.String("op", "shutdown"), slog.String("err", err.Error()))
		if code == exitOK {
			code = exitFlushError
		}
	}
	logger.Info("shutdown complete", slog.String("op", "shutdown"), slog.Int("exit_code", code), slog.Int64("duration_ms", time.Since(start).Milliseconds()))
	return code
}
