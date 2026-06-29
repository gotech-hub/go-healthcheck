package healthcheck_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gotech-hub/go-healthcheck"
)

func callHandler(handler http.Handler, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func newTestServer(opts ...healthcheck.Option) (*healthcheck.Server, http.Handler) {
	srv := healthcheck.New(0, opts...) // port 0 — we won't actually bind
	return srv, srv.Handler()
}

func TestLivez_AlwaysOK(t *testing.T) {
	_, h := newTestServer()
	rec := callHandler(h, "/livez")
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}
}

func TestReadyz_NoCheckers_OK(t *testing.T) {
	_, h := newTestServer()
	rec := callHandler(h, "/readyz")
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200 with no checkers, got %d", rec.Code)
	}
}

func TestReadyz_AllPass(t *testing.T) {
	srv, h := newTestServer()
	srv.Register("db", func(_ context.Context) error { return nil })
	srv.Register("cache", func(_ context.Context) error { return nil })

	rec := callHandler(h, "/readyz")
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", rec.Code)
	}

	var body struct {
		Status string            `json:"status"`
		Checks map[string]string `json:"checks"`
	}
	_ = json.NewDecoder(rec.Body).Decode(&body)
	if body.Status != "ok" {
		t.Errorf("expected status ok, got %s", body.Status)
	}
	for name, v := range body.Checks {
		if v != "ok" {
			t.Errorf("checker %s: expected ok, got %s", name, v)
		}
	}
}

func TestReadyz_FailingChecker_503(t *testing.T) {
	srv, h := newTestServer()
	srv.Register("db", func(_ context.Context) error { return errors.New("connection refused") })

	rec := callHandler(h, "/readyz")
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", rec.Code)
	}

	var body struct {
		Status string            `json:"status"`
		Checks map[string]string `json:"checks"`
	}
	_ = json.NewDecoder(rec.Body).Decode(&body)
	if body.Status != "error" {
		t.Errorf("expected status error, got %s", body.Status)
	}
}

func TestReadyz_MixedCheckers(t *testing.T) {
	srv, h := newTestServer()
	srv.Register("ok", func(_ context.Context) error { return nil })
	srv.Register("bad", func(_ context.Context) error { return errors.New("down") })

	rec := callHandler(h, "/readyz")
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503 when any checker fails, got %d", rec.Code)
	}
}
