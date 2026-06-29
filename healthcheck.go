// Package healthcheck provides a standalone management server exposing
// /livez, /readyz, and optionally /debug/pprof on a dedicated port.
// Intended for use across all gotech-hub services so the pattern is not
// copy-pasted into each service's bootstrap package.
//
// Usage:
//
//	srv := healthcheck.New(8080, healthcheck.WithPprof())
//	srv.Register("db", func(ctx context.Context) error { return db.PingContext(ctx) })
//	mgr.Register(bootstrap.Service{Name: "mgmt", Start: srv.Start, Stop: srv.Stop})
package healthcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/pprof" //nolint:gosec // pprof gated by WithPprof option
	"sync"
	"time"
)

// Checker reports whether a component is healthy. A non-nil error means the
// component is unhealthy; the error message is included in /readyz output.
type Checker func(ctx context.Context) error

// Option configures a Server.
type Option func(*Server)

// WithPprof enables /debug/pprof/* endpoints. Never use in production.
func WithPprof() Option { return func(s *Server) { s.pprofEnabled = true } }

// Server is an HTTP server that exposes /livez and /readyz endpoints.
type Server struct {
	srv          *http.Server
	mu           sync.RWMutex
	checkers     map[string]Checker
	pprofEnabled bool
}

// New creates a Server on the given port.
func New(port int, opts ...Option) *Server {
	s := &Server{checkers: make(map[string]Checker)}
	for _, o := range opts {
		o(s)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/livez", s.livez)
	mux.HandleFunc("/readyz", s.readyz)
	if s.pprofEnabled {
		mux.HandleFunc("/debug/pprof/", pprof.Index)
		mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	}
	s.srv = &http.Server{
		Addr:         fmt.Sprintf(":%d", port),
		Handler:      mux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 30 * time.Second,
	}
	return s
}

// Register adds a named Checker to the readiness probe. Safe to call before Start.
func (s *Server) Register(name string, fn Checker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checkers[name] = fn
}

// Handler returns the underlying http.Handler for testing without binding a port.
func (s *Server) Handler() http.Handler { return s.srv.Handler }

// Start begins serving. Blocks until the server closes. Satisfies runtime.Manager.
func (s *Server) Start() error {
	if err := s.srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// Stop gracefully shuts down the server. Satisfies runtime.Manager.
func (s *Server) Stop(ctx context.Context) error { return s.srv.Shutdown(ctx) }

func (s *Server) livez(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type readyzResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks,omitempty"`
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	checkers := make(map[string]Checker, len(s.checkers))
	for k, v := range s.checkers {
		checkers[k] = v
	}
	s.mu.RUnlock()

	type result struct {
		name string
		err  error
	}
	ch := make(chan result, len(checkers))
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	for name, fn := range checkers {
		n, f := name, fn
		go func() { ch <- result{name: n, err: f(ctx)} }()
	}

	checks := make(map[string]string, len(checkers))
	allOK := true
	for range checkers {
		res := <-ch
		if res.err != nil {
			checks[res.name] = res.err.Error()
			allOK = false
		} else {
			checks[res.name] = "ok"
		}
	}

	code := http.StatusOK
	status := "ok"
	if !allOK {
		code = http.StatusServiceUnavailable
		status = "error"
	}
	writeJSON(w, code, readyzResponse{Status: status, Checks: checks})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
