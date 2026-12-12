// Package web builds the app's HTTP handler. Routes are added here as tasks
// land; sessions, cross-origin protection and HSTS arrive in task 0-03.
package web

import "net/http"

// NewHandler returns the app's root handler.
func NewHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	return mux
}

// healthz is Railway's deploy health check. It reports that the process is
// serving; it does not check dependencies, so a database blip does not make
// Railway roll back a deploy.
func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("ok\n"))
}
