// SPDX-License-Identifier: MPL-2.0

// Command gomnom is the GoMnom server and its maintenance CLI.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	_ "time/tzdata" // household time zones must work on minimal images

	"github.com/RealNerDoe/GoMnom/internal/ai"
	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/buildinfo"
	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/httpapi"
	"github.com/RealNerDoe/GoMnom/internal/lock"
	"github.com/RealNerDoe/GoMnom/internal/metrics"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

const usage = `Usage: gomnom <command> [arguments]

Commands:
  run                   start the server (default)
  migrate               apply pending database migrations and exit
  backup <file>         write a consistent database backup (safe while running)
  restore [--force] <file>
                        replace the database with a backup (server must be stopped)
  user create-owner --email <e-mail> --name <name> [--household <name>]
                   [--timezone <tz>] [--locale de|en] [--password-stdin]
                        create a user owning a new household
  user set-password --email <e-mail> [--password-stdin]
                        reset a password and sign the user out everywhere
  user reset-2fa --email <e-mail>
                        remove a lost authenticator app (TOTP) of an account
  user list             list all accounts
  user disable|enable --email <e-mail>
                        block an account (signs it out) or unblock it
  household list        list all households with members and recipes
  household delete --id <id> --name <exact name>
                        delete a household with all its data
  seed --household <id> add the vegetarian starter recipes to a household
  nutrition import --source <name> [--as-of YYYY-MM] <file.csv>
                        import nutrition data per 100 g for built-in ingredients
  healthcheck           exit 0 if the local server answers /healthz (for containers)
  mcp --url <base URL>  serve the agent job API as an MCP server on stdio; the
                        token comes from GOMNOM_MCP_TOKEN or --token-file
  version               print the version

Configuration is read from GOMNOM_* environment variables and an optional
.env file; see docs/en/README.md.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	cmd := "run"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "run", "serve":
		err = cmdRun(stderr)
	case "migrate":
		err = cmdMigrate(stdout)
	case "backup":
		err = cmdBackup(args, stdout)
	case "restore":
		err = cmdRestore(args, stdout)
	case "user":
		err = cmdUser(args, os.Stdin, stdout)
	case "household":
		err = cmdHousehold(args, stdout)
	case "seed":
		err = cmdSeed(args, stdout)
	case "nutrition":
		err = cmdNutrition(args, stdout)
	case "healthcheck":
		err = cmdHealthcheck()
	case "mcp":
		err = cmdMCP(args, os.Stdin, stdout)
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, buildinfo.Version)
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "gomnom %s: %v\n", cmd, err)
		return 1
	}
	return 0
}

func loadConfig() (config.Config, []string, error) {
	res, err := config.FromEnvironment()
	if err != nil {
		return config.Config{}, nil, fmt.Errorf("invalid configuration:\n%w", err)
	}
	return res.Config, res.Warnings, nil
}

func newLogger(cfg config.Config, w io.Writer) *slog.Logger {
	var level slog.Level
	_ = level.UnmarshalText([]byte(cfg.LogLevel))
	opts := &slog.HandlerOptions{Level: level}
	if cfg.LogFormat == "text" {
		return slog.New(slog.NewTextHandler(w, opts))
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}

// openMigrated takes the process lock, opens the database and migrates it.
func openMigrated(ctx context.Context, cfg config.Config, logger *slog.Logger) (*storage.DB, *lock.Lock, error) {
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o700); err != nil {
		return nil, nil, err
	}
	lk, err := lock.Acquire(cfg.DBPath)
	if err != nil {
		return nil, nil, err
	}
	db, err := storage.Open(ctx, cfg.DBPath)
	if err != nil {
		_ = lk.Release()
		return nil, nil, err
	}
	res, err := db.Migrate(ctx, storage.MigrateOptions{BackupDir: cfg.BackupDir})
	if err != nil {
		db.Close()
		_ = lk.Release()
		return nil, nil, err
	}
	if res.To != res.From {
		logger.Info("database migrated", slog.Int("from", res.From), slog.Int("to", res.To), slog.String("backup", res.BackupPath))
	}
	return db, lk, nil
}

func cmdRun(logOut io.Writer) error {
	cfg, warnings, err := loadConfig()
	if err != nil {
		return err
	}
	logger := newLogger(cfg, logOut)
	for _, w := range warnings {
		logger.Warn(w)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, lk, err := openMigrated(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer func() { _ = lk.Release() }()
	defer db.Close()

	idem := storage.NewIdempotencyStore(db, nil)
	svc := service.New(db, auth.NewHasher(auth.DefaultArgon2, 2), service.DefaultOptions, nil, logger)
	svc.ConfigureOIDC(cfg.OIDC, nil)
	svc.ConfigureURLImport(cfg.URLImport, nil)
	svc.ConfigureHosting(cfg.SignupEnabled, service.Quotas(cfg.Quotas))
	svc.ConfigureOAuth(cfg.MCPHTTP(), cfg.PublicBaseURL, nil)
	if err := svc.SyncCatalog(ctx); err != nil {
		return fmt.Errorf("ingredient catalog: %w", err)
	}
	var obs httpapi.Observer
	var m *metrics.Metrics
	aiMetrics := ai.NewMetrics()
	if cfg.MetricsListenAddr != "" {
		m = metrics.New(buildinfo.Version)
		obs = m
		if err := m.Register(aiMetrics.Collectors()...); err != nil {
			return fmt.Errorf("ai metrics: %w", err)
		}
	}
	var aiClient *ai.Client
	if cfg.AIMode == config.AIModeInternalProvider {
		if aiClient, err = ai.NewClient(cfg.AI, nil); err != nil {
			return fmt.Errorf("ai provider: %w", err)
		}
		if aiClient == nil {
			return errors.New("ai provider: not configured")
		}
		logger.Info("ai provider configured", slog.String("provider", cfg.AI.Provider), slog.String("model", aiClient.Provider.Model()))
	}
	svc.ConfigureAI(cfg.AIMode, aiClient, aiMetrics)
	svc.ConfigureAILimit(cfg.AI.MaxRequestsPerMonth)
	if err := configureNotifications(ctx, cfg, svc); err != nil {
		return err
	}
	if err := configureTwoFactor(ctx, cfg, svc, logger); err != nil {
		return err
	}

	handler := httpapi.NewHandler(httpapi.Deps{Config: cfg, DB: db, Service: svc, Idempotency: idem, Logger: logger, Observer: obs})
	srv := newServer(cfg.ListenAddr, handler, logger)

	errs := make(chan error, 2)
	go func() { errs <- serve(srv) }()
	var metricsSrv *http.Server
	if m != nil {
		metricsSrv = newServer(cfg.MetricsListenAddr, m.Handler(), logger)
		go func() { errs <- serve(metricsSrv) }()
	}
	go janitor(ctx, idem, svc, logger)
	go svc.RunScheduler(ctx)
	go svc.RunAIWorker(ctx)
	go svc.RunNotifier(ctx)

	logger.Info("gomnom started",
		slog.String("version", buildinfo.Version),
		slog.String("listen", cfg.ListenAddr),
		slog.Bool("ui", cfg.UIEnabled),
		slog.Bool("mcp_http", cfg.MCPHTTP()),
		slog.String("metrics", cfg.MetricsListenAddr),
		slog.Int("schema", storage.LatestVersion()))

	select {
	case <-ctx.Done():
	case err := <-errs:
		if err != nil {
			return err
		}
	}
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	err = srv.Shutdown(shutdownCtx)
	if metricsSrv != nil {
		err = errors.Join(err, metricsSrv.Shutdown(shutdownCtx))
	}
	return err
}

func newServer(addr string, h http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// No WriteTimeout: server-sent events in later phases are long-lived.
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 64 << 10,
		ErrorLog:       slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
}

func serve(srv *http.Server) error {
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("listen on %s: %w", srv.Addr, err)
	}
	return nil
}

// janitor removes expired idempotency records and sessions once an hour.
func janitor(ctx context.Context, idem *storage.IdempotencyStore, svc *service.Service, logger *slog.Logger) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if n, err := idem.PurgeExpired(ctx); err != nil && ctx.Err() == nil {
			logger.Warn("purge idempotency keys", slog.Any("error", err))
		} else if n > 0 {
			logger.Debug("purged idempotency keys", slog.Int64("count", n))
		}
		if _, err := svc.PurgeExpiredCeremonies(ctx); err != nil && ctx.Err() == nil {
			logger.Warn("purge webauthn ceremonies", slog.Any("error", err))
		}
		if n, err := svc.PurgeExpired(ctx); err != nil && ctx.Err() == nil {
			logger.Warn("purge sessions", slog.Any("error", err))
		} else if n > 0 {
			logger.Debug("purged sessions", slog.Int64("count", n))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func cmdMigrate(stdout io.Writer) error {
	cfg, _, err := loadConfig()
	if err != nil {
		return err
	}
	ctx := context.Background()
	lk, err := lock.Acquire(cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() { _ = lk.Release() }()
	db, err := storage.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	res, err := db.Migrate(ctx, storage.MigrateOptions{BackupDir: cfg.BackupDir})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "schema version %d -> %d\n", res.From, res.To)
	if res.BackupPath != "" {
		fmt.Fprintf(stdout, "backup written to %s\n", res.BackupPath)
	}
	return nil
}

func cmdBackup(args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: gomnom backup <file>")
	}
	cfg, _, err := loadConfig()
	if err != nil {
		return err
	}
	if _, err := os.Stat(cfg.DBPath); err != nil {
		return fmt.Errorf("database %s: %w", cfg.DBPath, err)
	}
	ctx := context.Background()
	db, err := storage.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := db.Backup(ctx, args[0]); err != nil {
		return err
	}
	fmt.Fprintln(stdout, args[0])
	return nil
}

func cmdRestore(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	force := fs.Bool("force", false, "replace an existing database (it is kept with a .replaced-<time> suffix)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: gomnom restore [--force] <file>")
	}
	cfg, _, err := loadConfig()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o700); err != nil {
		return err
	}
	lk, err := lock.Acquire(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("%w; stop the server before restoring", err)
	}
	defer func() { _ = lk.Release() }()
	res, err := storage.Restore(context.Background(), fs.Arg(0), cfg.DBPath, storage.RestoreOptions{Force: *force})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "restored schema version %d into %s\n", res.SchemaVersion, cfg.DBPath)
	if res.ReplacedPath != "" {
		fmt.Fprintf(stdout, "previous database kept as %s\n", res.ReplacedPath)
	}
	if res.SchemaVersion < storage.LatestVersion() {
		fmt.Fprintf(stdout, "migrations to version %d run on the next start\n", storage.LatestVersion())
	}
	return nil
}

// cmdHealthcheck probes the local server; distroless images have no curl.
func cmdHealthcheck() error {
	cfg, _, err := loadConfig()
	if err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(cfg.ListenAddr)
	if err != nil {
		return err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz returned %s", resp.Status)
	}
	return nil
}
