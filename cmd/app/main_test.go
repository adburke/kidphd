package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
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

func TestServeAnswersHealthCheckAndShutsDown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Port 0 picks a free port.
	env := func(k string) string {
		if k == "PORT" {
			return "0"
		}
		return ""
	}
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"serve"}, env, discard, ready) }()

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

func TestServeFailsOnBadPort(t *testing.T) {
	env := func(k string) string {
		if k == "PORT" {
			return "not-a-port"
		}
		return ""
	}
	if err := run(context.Background(), []string{"serve"}, env, discard, nil); err == nil {
		t.Fatal("want error for bad port, got nil")
	}
}
