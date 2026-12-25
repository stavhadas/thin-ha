// Package httpapi owns the HTTP surface of the core: the REST API under
// /api/v1, the WebSocket endpoint, /health and the static UI (arch §4.1).
// Handlers call the service layer only (arch §4.2); they never touch the store.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/version"
)

// Role is the minimum role a route needs; it matches the operation's
// x-role in api/openapi.yaml (contracts.md §2.8).
type Role string

// Roles, from least to most privileged.
const (
	RolePublic Role = "public"
	RoleUser   Role = "user"
	RoleAdmin  Role = "admin"
)

// Route is one registered endpoint. Routes with API set to true must appear
// in api/openapi.yaml with the same method, path and role (CT-3).
type Route struct {
	Method  string
	Path    string
	Role    Role
	API     bool
	Handler http.Handler
	// OwnAuth marks a handler that authenticates by itself: the WebSocket,
	// which also takes an API token in its first message.
	OwnAuth bool
	// LANOnly routes answer 404 through remote access (FR-67).
	LANOnly bool
}

// Options configures the HTTP handler.
type Options struct {
	Clock   clock.Clock  // source of time for uptime
	Started time.Time    // when the core started
	UI      http.Handler // serves the static UI; nil serves nothing
	// Service answers the API. Routes are registered even when it is nil
	// (tools/routes lists them without running a core).
	Service *service.Service
	// OriginPatterns are extra hosts allowed to open the WebSocket and to
	// send changes with a session cookie; the server's own origin is always
	// allowed.
	OriginPatterns []string
	Logger         *slog.Logger
}

// Server is the HTTP handler of the core.
type Server struct {
	opts   Options
	routes []Route
	mux    *http.ServeMux

	wsCtx    context.Context
	wsCancel context.CancelFunc
}

// New returns the HTTP handler with every route registered.
func New(opts Options) *Server {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	s := &Server{opts: opts, mux: http.NewServeMux()}
	s.wsCtx, s.wsCancel = context.WithCancel(context.Background())
	s.add(Route{Method: http.MethodGet, Path: "/health", Role: RolePublic, API: true, Handler: http.HandlerFunc(s.health)})
	s.addAuth()
	s.addUsers()
	s.addOnboarding()
	s.addTLS()
	s.addREST()
	s.addEdits()
	s.addLinks()
	s.addScenes()
	s.addAutomations()
	s.addSettings()
	s.addRemote()
	s.addHistory()
	s.addWS()
	if opts.UI != nil {
		s.add(Route{Method: http.MethodGet, Path: "/", Role: RolePublic, Handler: opts.UI})
	}
	return s
}

// ServeHTTP dispatches a request to its route.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY") // no clickjacking of the controls
	h.Set("Referrer-Policy", "same-origin")
	s.mux.ServeHTTP(w, r)
}

// Routes returns every registered route, in registration order.
func (s *Server) Routes() []Route {
	return append([]Route(nil), s.routes...)
}

func (s *Server) add(rt Route) {
	s.routes = append(s.routes, rt)
	s.mux.Handle(rt.Method+" "+rt.Path, s.guard(rt))
}

// health is the response of GET /health (schema Health in api/openapi.yaml).
type health struct {
	Status  string `json:"status"`
	Version string `json:"version"`
	UptimeS int64  `json:"uptime_s"`
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, health{
		Status:  "ok",
		Version: version.String(),
		UptimeS: int64(s.opts.Clock.Now().Sub(s.opts.Started) / time.Second),
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
