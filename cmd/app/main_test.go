package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/adburke/kidphd/internal/session"
	"github.com/adburke/kidphd/internal/web"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestRunRejectsMissingOrUnknownCommand(t *testing.T) {
	env := func(string) string { return "" }

	if err := run(context.Background(), nil, env, discard, nil); err == nil {
		t.Error("no command: want error, got nil")
	}
	err := run(context.Background(), []string{"bogus"}, env, discard, nil)
	if err == nil || !strings.Contains(err.Error(), `unknown command "bogus"`) {
		t.Errorf("unknown command: got %v", err)
	}
}

func TestServeFailsWithoutDatabaseURL(t *testing.T) {
	env := func(string) string { return "" }
	err := run(context.Background(), []string{"serve"}, env, discard, nil)
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("got %v, want an error naming DATABASE_URL", err)
	}
}

func TestLoadConfig(t *testing.T) {
	good := map[string]string{
		"DATABASE_URL":       "postgres://localhost/x",
		"APP_BASE_URL":       "https://app.example.com/",
		"WORKOS_CLIENT_ID":   "client_123",
		"WORKOS_API_KEY":     "sk_test_secret",
		"STAFF_EMAIL_DOMAIN": "company.example",
	}
	with := func(k, v string) func(string) string {
		return func(name string) string {
			if name == k {
				return v
			}
			return good[name]
		}
	}

	cfg, err := loadConfig(with("", ""))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.baseURL != "https://app.example.com" {
		t.Errorf("baseURL = %q, want trailing slash trimmed", cfg.baseURL)
	}
	if _, err := loadConfig(with("APP_BASE_URL", "http://localhost:8080")); err != nil {
		t.Errorf("localhost over http: %v", err)
	}

	_, err = loadConfig(func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL, APP_BASE_URL, WORKOS_CLIENT_ID, WORKOS_API_KEY, STAFF_EMAIL_DOMAIN") {
		t.Errorf("all missing: got %v", err)
	}

	for _, bad := range []struct{ k, v string }{
		{"APP_BASE_URL", "http://app.example.com"},
		{"APP_BASE_URL", "https://app.example.com/path"},
		{"APP_BASE_URL", "app.example.com"},
		{"STAFF_EMAIL_DOMAIN", "@company.example"},
		{"STAFF_EMAIL_DOMAIN", "localhost"},
	} {
		if _, err := loadConfig(with(bad.k, bad.v)); err == nil {
			t.Errorf("%s=%q: want error", bad.k, bad.v)
		}
	}
	if _, err := loadConfig(with("WORKOS_API_KEY", "")); err == nil || strings.Contains(err.Error(), "sk_test") {
		t.Errorf("missing key: got %v", err)
	}
}

func TestListenAndServeAnswersHealthCheckAndShutsDown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ready := make(chan string, 1)
	done := make(chan error, 1)
	// Port 0 picks a free port.
	go func() {
		done <- listenAndServe(ctx, web.NewHandler(web.Deps{Sessions: session.NewStore(nil), Logger: discard}), "0", discard, ready)
	}()

	var addr string
	select {
	case addr = <-ready:
	case err := <-done:
		t.Fatalf("server exited early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not start")
	}

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdown returned %v", err)
		}
	case <-time.After(25 * time.Second):
		t.Fatal("server did not shut down")
	}
}

func TestListenAndServeFailsOnBadPort(t *testing.T) {
	if err := listenAndServe(context.Background(), web.NewHandler(web.Deps{Sessions: session.NewStore(nil), Logger: discard}), "not-a-port", discard, nil); err == nil {
		t.Fatal("want error for bad port, got nil")
	}
}
