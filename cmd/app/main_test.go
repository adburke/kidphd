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

func TestListenAndServeAnswersHealthCheckAndShutsDown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ready := make(chan string, 1)
	done := make(chan error, 1)
	// Port 0 picks a free port.
	go func() {
		done <- listenAndServe(ctx, web.NewHandler(session.NewStore(nil), discard), "0", discard, ready)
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
	if err := listenAndServe(context.Background(), web.NewHandler(session.NewStore(nil), discard), "not-a-port", discard, nil); err == nil {
		t.Fatal("want error for bad port, got nil")
	}
}
