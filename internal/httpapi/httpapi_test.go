package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/version"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestHealth(t *testing.T) {
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	c := clock.NewFake(start)
	s := New(Options{Clock: c, Started: start})
	c.Advance(42*time.Second + 900*time.Millisecond)

	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/health", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	var got map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"status": "ok", "version": version.String(), "uptime_s": float64(42)}
	if len(got) != len(want) {
		t.Fatalf("body = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
}

func TestHealthRejectsOtherMethods(t *testing.T) {
	s := New(Options{Clock: clock.NewFake(time.Time{})})
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/health", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /health = %d, want 405", rec.Code)
	}
}

func TestRoutesAndUI(t *testing.T) {
	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	s := New(Options{Clock: clock.NewFake(time.Time{}), UI: ui})

	routes := s.Routes()
	if len(routes) != 53 {
		t.Fatalf("Routes() has %d entries, want 53", len(routes))
	}
	if r := routes[0]; r.Method != http.MethodGet || r.Path != "/health" || r.Role != RolePublic || !r.API {
		t.Fatalf("routes[0] = %+v", r)
	}
	if routes[len(routes)-1].API {
		t.Fatal("the UI route must not be an API route")
	}

	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/index.html", nil))
	if rec.Code != http.StatusTeapot {
		t.Fatalf("GET /index.html = %d, want the UI handler", rec.Code)
	}
}
