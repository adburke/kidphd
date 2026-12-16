// Command app runs the course platform. The "serve" subcommand starts the web
// server; the daily job will be added as another subcommand (task 1-19).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	// Embed the time zone database so organization time zones work in the
	// minimal container image, which has no /usr/share/zoneinfo.
	_ "time/tzdata"

	"github.com/adburke/kidphd/internal/auth"
	"github.com/adburke/kidphd/internal/db"
	"github.com/adburke/kidphd/internal/session"
	"github.com/adburke/kidphd/internal/web"
	"github.com/adburke/kidphd/internal/workos"
	"github.com/adburke/kidphd/migrations"
)

const usage = `usage: app <command>

commands:
  serve   apply database migrations, then run the web server
          (needs $DATABASE_URL, $APP_BASE_URL, $WORKOS_CLIENT_ID,
          $WORKOS_API_KEY and $STAFF_EMAIL_DOMAIN; listens on $PORT,
          default 8080)`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(ctx, os.Args[1:], os.Getenv, logger, nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run dispatches a subcommand. ready, if not nil, receives the server's
// listening address once it accepts connections; tests use it.
func run(ctx context.Context, args []string, getenv func(string) string, logger *slog.Logger, ready chan<- string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "serve":
		return serve(ctx, getenv, logger, ready)
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
}

// serve connects to Postgres, applies any pending migrations, and then serves
// HTTP. Migrating before listening means Railway's health check passes only
// once the schema is current.
func serve(ctx context.Context, getenv func(string) string, logger *slog.Logger, ready chan<- string) error {
	cfg, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	applied, err := db.Migrate(ctx, pool, migrations.FS)
	if err != nil {
		return err
	}
	logger.Info("migrations applied", "count", len(applied), "names", applied)

	port := getenv("PORT")
	if port == "" {
		port = "8080"
	}
	handler := web.NewHandler(web.Deps{
		Sessions: session.NewStore(pool),
		Accounts: auth.NewAccounts(pool, cfg.staffEmailDomain),
		WorkOS:   workos.New(cfg.workosClientID, cfg.workosAPIKey, workos.DefaultBaseURL),
		BaseURL:  cfg.baseURL,
		Logger:   logger,
	})
	return listenAndServe(ctx, handler, port, logger, ready)
}

// config is the server's settings, all from environment variables.
type config struct {
	databaseURL      string
	baseURL          string
	workosClientID   string
	workosAPIKey     string
	staffEmailDomain string
}

// loadConfig reads and checks the settings, naming every missing variable
// at once. It never includes a value in an error, since some are secrets.
func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		databaseURL:      getenv("DATABASE_URL"),
		baseURL:          strings.TrimRight(getenv("APP_BASE_URL"), "/"),
		workosClientID:   getenv("WORKOS_CLIENT_ID"),
		workosAPIKey:     getenv("WORKOS_API_KEY"),
		staffEmailDomain: getenv("STAFF_EMAIL_DOMAIN"),
	}
	var missing []string
	for _, v := range []struct{ name, value string }{
		{"DATABASE_URL", cfg.databaseURL},
		{"APP_BASE_URL", cfg.baseURL},
		{"WORKOS_CLIENT_ID", cfg.workosClientID},
		{"WORKOS_API_KEY", cfg.workosAPIKey},
		{"STAFF_EMAIL_DOMAIN", cfg.staffEmailDomain},
	} {
		if v.value == "" {
			missing = append(missing, v.name)
		}
	}
	if len(missing) > 0 {
		return config{}, fmt.Errorf("missing environment variables: %s", strings.Join(missing, ", "))
	}

	u, err := url.Parse(cfg.baseURL)
	local := err == nil && u.Scheme == "http" && u.Hostname() == "localhost"
	if err != nil || (u.Scheme != "https" && !local) || u.Host == "" || u.Path != "" || u.RawQuery != "" {
		return config{}, errors.New("APP_BASE_URL must be an origin such as https://app.example.com (http only for localhost)")
	}
	if strings.ContainsAny(cfg.staffEmailDomain, "@ ") || !strings.Contains(cfg.staffEmailDomain, ".") {
		return config{}, errors.New("STAFF_EMAIL_DOMAIN must be a bare domain such as example.com")
	}
	return cfg, nil
}

// listenAndServe serves handler on port until ctx is cancelled, then shuts
// down gracefully.
func listenAndServe(ctx context.Context, handler http.Handler, port string, logger *slog.Logger, ready chan<- string) error {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	ln, err := net.Listen("tcp", net.JoinHostPort("", port))
	if err != nil {
		return fmt.Errorf("listen on port %s: %w", port, err)
	}
	logger.Info("server listening", "addr", ln.Addr().String())
	if ready != nil {
		ready <- ln.Addr().String()
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	// Railway sends SIGTERM on redeploy; let in-flight requests finish.
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}
