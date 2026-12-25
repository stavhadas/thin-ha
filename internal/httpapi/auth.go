package httpapi

import (
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/stavhadas/thin-ha/internal/service"
)

// Session cookies (contracts.md §2.8). Over plain HTTP the cookie can't be
// Secure, and a browser that holds a Secure cookie refuses to replace it
// from an insecure page, so plain HTTP has its own name (decision 0016).
const (
	cookieName     = "thinha_session"
	cookieNameHTTP = "thinha_session_http"
	// The hub decides when a session ends (30 days idle), so the cookie
	// lives as long as browsers allow.
	cookieMaxAge = 400 * 24 * 60 * 60
)

// secure reports whether the browser uses HTTPS. For remote requests
// tailscaled ends TLS and passes them on over loopback.
func secure(r *http.Request) bool { return r.TLS != nil || isRemote(r) }

func cookieNameFor(r *http.Request) string {
	if !secure(r) {
		return cookieNameHTTP
	}
	return cookieName
}

// sessionCookie returns the request's session cookie, "" if it has none.
func sessionCookie(r *http.Request) string {
	c, err := r.Cookie(cookieNameFor(r))
	if err != nil {
		return ""
	}
	return c.Value
}

// setSession sets the session cookie, or clears it if value is "".
func setSession(w http.ResponseWriter, r *http.Request, value string) {
	age := cookieMaxAge
	if value == "" {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: cookieNameFor(r), Value: value, Path: "/", MaxAge: age,
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteStrictMode}) // #nosec G124 -- plain HTTP is opt-in (FR-64)
}

// clientOf says where a request comes from.
func clientOf(r *http.Request) service.Client {
	if from, ok := remoteOf(r); ok {
		return service.Client{IP: from.ip, UserAgent: r.UserAgent(), Remote: true}
	}
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	return service.Client{IP: ip, UserAgent: r.UserAgent()}
}

var errUnauthenticated = &service.Error{Code: service.CodeUnauthenticated, Detail: "log in, or send a valid API token"}

// guard authenticates a route's requests and checks the role the route
// needs (FR-102). The service checks roles again for every change, so a
// route with the wrong role here can't open a hole.
func (s *Server) guard(rt Route) http.Handler {
	if rt.LANOnly {
		rt.LANOnly = false
		next := s.guard(rt)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isRemote(r) {
				writeError(w, &service.Error{Code: service.CodeNotFound, Detail: "not available through remote access"})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	if rt.OwnAuth {
		return rt.Handler
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rt.Role == RolePublic {
			// Another site must not log a browser in or create the admin.
			if !safeMethod(r.Method) && s.origin(r) == originForeign {
				writeError(w, errCrossSite)
				return
			}
			rt.Handler.ServeHTTP(w, r)
			return
		}
		p, err := s.authenticate(r)
		if err != nil {
			writeError(w, err)
			return
		}
		if rt.Role == RoleAdmin && p.Role != service.RoleAdmin {
			writeError(w, &service.Error{Code: service.CodeForbidden, Detail: "this needs the admin role"})
			return
		}
		rt.Handler.ServeHTTP(w, r.WithContext(service.WithPrincipal(r.Context(), p)))
	})
}

// authenticate returns who a request acts for. An Authorization header
// wins over the cookie.
func (s *Server) authenticate(r *http.Request) (service.Principal, error) {
	if s.opts.Service == nil {
		return service.Principal{}, errUnauthenticated
	}
	if h := r.Header.Get("Authorization"); h != "" {
		scheme, token, _ := strings.Cut(h, " ")
		if p, ok := s.opts.Service.AuthenticateToken(strings.TrimSpace(token), isRemote(r)); ok && strings.EqualFold(scheme, "Bearer") {
			return p, nil
		}
		return service.Principal{}, errUnauthenticated
	}
	p, ok := s.opts.Service.AuthenticateSession(sessionCookie(r), isRemote(r))
	if !ok {
		return service.Principal{}, errUnauthenticated
	}
	// CSRF: a browser sends the cookie whoever wrote the page, so a change
	// must prove that it comes from the hub's own UI (arch §10).
	if !safeMethod(r.Method) && s.origin(r) != originOwn {
		return service.Principal{}, errCrossSite
	}
	return p, nil
}

var errCrossSite = &service.Error{Code: service.CodeForbidden, Detail: "cross-site request refused"}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

type origin int

const (
	originUnknown origin = iota // no header says: not a browser
	originOwn
	originForeign
)

// origin tells whether a request comes from the hub's own pages.
func (s *Server) origin(r *http.Request) origin {
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || u.Host == "" { // also "null"
			return originForeign
		}
		if strings.EqualFold(u.Host, r.Host) {
			return originOwn
		}
		for _, p := range s.opts.OriginPatterns {
			if ok, err := path.Match(strings.ToLower(p), strings.ToLower(u.Host)); err == nil && ok {
				return originOwn
			}
		}
		return originForeign
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "":
		return originUnknown
	case "same-origin":
		return originOwn
	}
	return originForeign
}

func (s *Server) addAuth() {
	for _, r := range []struct {
		method, path string
		role         Role
		h            http.HandlerFunc
	}{
		{http.MethodPost, "/auth/login", RolePublic, s.login},
		{http.MethodPost, "/auth/logout", RoleUser, s.logout},
		{http.MethodGet, "/auth/me", RoleUser, s.getMe},
		{http.MethodGet, "/auth/sessions", RoleUser, s.listSessions},
		{http.MethodDelete, "/auth/sessions/{session_id}", RoleUser, s.revokeSession},
		{http.MethodGet, "/tokens", RoleAdmin, s.listTokens},
		{http.MethodPost, "/tokens", RoleAdmin, s.createToken},
		{http.MethodDelete, "/tokens/{token_id}", RoleAdmin, s.revokeToken},
	} {
		s.add(Route{Method: r.method, Path: API + r.path, Role: r.role, API: true, Handler: r.h})
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &body); err != nil {
		writeError(w, bodyError("/username", "the body must be {username, password}"))
		return
	}
	secret, u, err := s.opts.Service.Login(r.Context(), body.Username, body.Password, clientOf(r))
	if err != nil {
		writeError(w, err)
		return
	}
	setSession(w, r, secret)
	writeJSON(w, http.StatusOK, map[string]any{"user": userJSON(u)})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Service.Logout(r.Context()); err != nil {
		writeError(w, err)
		return
	}
	setSession(w, r, "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request) {
	u, err := s.opts.Service.Me(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": userJSON(u)})
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.opts.Service.Sessions(r.Context(), r.URL.Query().Get("user_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	current := service.PrincipalOf(r.Context()).SessionID
	out := []map[string]any{}
	for _, v := range list {
		out = append(out, map[string]any{"id": v.ID, "user_id": v.UserID, "created_at": ts(v.CreatedAt),
			"last_seen_at": ts(v.LastSeen), "user_agent": v.UserAgent, "ip": v.IP, "origin": originName(v.Remote), "current": v.ID == current})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

func originName(remote bool) string {
	if remote {
		return "remote"
	}
	return "lan"
}

func (s *Server) revokeSession(w http.ResponseWriter, r *http.Request) {
	noContent(w, s.opts.Service.RevokeSession(r.Context(), r.PathValue("session_id")))
}

// noContent answers 204, or the error.
func noContent(w http.ResponseWriter, err error) {
	if err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func tokenJSON(k service.Token) map[string]any {
	var used any
	if !k.LastUsed.IsZero() {
		used = ts(k.LastUsed)
	}
	return map[string]any{"id": k.ID, "name": k.Name, "user_id": k.UserID, "created_at": ts(k.CreatedAt), "last_used_at": used,
		"remote_allowed": k.RemoteAllowed}
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.opts.Service.Tokens(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	out := []map[string]any{}
	for _, k := range list {
		out = append(out, tokenJSON(k))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name          string `json:"name"`
		UserID        string `json:"user_id"`
		RemoteAllowed bool   `json:"remote_allowed"`
	}
	if err := decode(r, &body); err != nil {
		writeError(w, bodyError("/name", "the body must be {name, user_id?, remote_allowed?}"))
		return
	}
	secret, k, err := s.opts.Service.CreateToken(r.Context(), body.Name, body.UserID, body.RemoteAllowed)
	if err != nil {
		writeError(w, err)
		return
	}
	out := tokenJSON(k)
	out["secret"] = secret
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request) {
	noContent(w, s.opts.Service.RevokeToken(r.Context(), r.PathValue("token_id")))
}
