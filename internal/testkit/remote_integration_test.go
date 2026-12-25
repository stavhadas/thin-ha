//go:build integration

package testkit_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/stavhadas/thin-ha/internal/httpapi"
	"github.com/stavhadas/thin-ha/internal/testkit"
)

const loginAdmin = `{"username":"admin","password":"` + testkit.Password + `"}`

// remoteLogin logs in through the remote listener and returns the cookie value.
func remoteLogin(t *testing.T, k *testkit.Kit) string {
	t.Helper()
	status, body, h := k.RemoteDo(http.MethodPost, "/api/v1/auth/login", loginAdmin, "", nil)
	if status != http.StatusOK {
		t.Fatalf("remote login = %d %s", status, body)
	}
	resp := http.Response{Header: h}
	for _, c := range resp.Cookies() {
		if c.Name == testkit.RemoteCookie && c.Secure && c.HttpOnly && c.SameSite == http.SameSiteStrictMode {
			return c.Value
		}
	}
	t.Fatalf("no secure session cookie in %v", h)
	return ""
}

func dialRemote(t *testing.T, k *testkit.Kit, origin, secret string) (*wsClient, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h := http.Header{"Origin": {origin}}
	if secret != "" {
		h.Set("Cookie", testkit.RemoteCookie+"="+secret)
	}
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(k.RemoteURL, "http")+"/api/v1/ws",
		&websocket.DialOptions{HTTPHeader: h, Host: testkit.RemoteHost})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		if resp == nil {
			t.Fatal(err)
		}
		return nil, resp.StatusCode
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	return &wsClient{t: t, c: c}, resp.StatusCode
}

// TestRemoteEveryRouteNeedsAuth is G-19 on the remote listener: only /health
// and login answer without one, and a LAN login or token doesn't count.
func TestRemoteEveryRouteNeedsAuth(t *testing.T) {
	k := testkit.Start(t)
	var tok struct{ Secret string }
	if c := k.JSON(http.MethodPost, "/api/v1/tokens", `{"name":"lan"}`, &tok); c != http.StatusCreated {
		t.Fatal(c)
	}
	open := map[string]bool{"GET /health": true, "POST /api/v1/auth/login": true}
	hidden := map[string]bool{"GET /api/v1/onboarding": true, "POST /api/v1/onboarding/admin": true, "POST /api/v1/onboarding/location": true,
		"POST /api/v1/onboarding/complete": true, "GET /api/v1/system/tls/ca.pem": true}
	for _, r := range k.API.Routes() {
		name := r.Method + " " + r.Path
		want := http.StatusUnauthorized
		if hidden[name] {
			want = http.StatusNotFound
		} else if r.Role == httpapi.RolePublic && !open[name] {
			t.Errorf("%s is public on the remote listener", name)
		}
		if open[name] || r.OwnAuth {
			continue
		}
		path := strings.NewReplacer("{", "", "}", "").Replace(r.Path)
		for what, h := range map[string]map[string]string{"no login": nil, "a LAN session": {"Cookie": testkit.RemoteCookie + "=" + k.Cookie + "; " + testkit.SessionCookie + "=" + k.Cookie},
			"a LAN token": {"Authorization": "Bearer " + tok.Secret}} {
			if status, _, _ := k.RemoteDo(r.Method, path, "", "", h); status != want {
				t.Errorf("%s with %s = %d, want %d", name, what, status, want)
			}
		}
	}
	if status, _, _ := k.RemoteDo(http.MethodGet, "/health", "", "", map[string]string{"Host": "thin-ha.local"}); status != http.StatusMisdirectedRequest {
		t.Errorf("another host name = %d", status)
	}
}

func TestRemoteSession(t *testing.T) {
	k := testkit.Start(t)
	secret := remoteLogin(t, k)
	if status, _, _ := k.DoWith(http.MethodGet, "/api/v1/auth/me", "", cookie(secret)); status != http.StatusUnauthorized {
		t.Fatalf("a remote session on the LAN = %d", status)
	}
	for origin, want := range map[string]int{"https://" + testkit.RemoteHost: http.StatusCreated, "https://thin-ha.local": http.StatusForbidden,
		"https://evil.example": http.StatusForbidden, "": http.StatusForbidden} {
		if status, body, _ := k.RemoteDo(http.MethodPost, "/api/v1/areas", `{"name":"R`+origin[max(0, len(origin)-3):]+`"}`, secret, map[string]string{"Origin": origin}); status != want {
			t.Errorf("a change from %q = %d %s", origin, status, body)
		}
	}
	var list struct {
		Sessions []struct {
			Origin, IP string
			Current    bool
		}
	}
	_, body, _ := k.RemoteDo(http.MethodGet, "/api/v1/auth/sessions", "", secret, nil)
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	origins := map[string]bool{}
	for _, s := range list.Sessions {
		origins[s.Origin] = true
		if s.Current != (s.Origin == "remote") || s.Origin == "remote" && s.IP != "203.0.113.9" {
			t.Errorf("session = %+v", s)
		}
	}
	if len(list.Sessions) != 2 || !origins["lan"] || !origins["remote"] {
		t.Fatalf("sessions = %+v", list)
	}
	// Each remote login is announced, a LAN login isn't.
	login(t, k, "admin", testkit.Password)
	var inbox struct {
		Items []struct {
			Title  string
			Source struct{ Kind, ID string }
		}
	}
	k.JSON(http.MethodGet, "/api/v1/notifications", "", &inbox)
	if len(inbox.Items) != 1 || inbox.Items[0].Title != "New remote login" || inbox.Items[0].Source.Kind != "system" {
		t.Fatalf("inbox = %+v", inbox)
	}
}

// TestRemoteBruteForce: the lockout applies remotely and leaves the LAN alone.
func TestRemoteBruteForce(t *testing.T) {
	k := testkit.Start(t)
	for range 10 {
		if status, _, _ := k.RemoteDo(http.MethodPost, "/api/v1/auth/login", `{"username":"admin","password":"guess"}`, "", nil); status != http.StatusUnauthorized {
			t.Fatalf("a wrong password = %d", status)
		}
	}
	other := map[string]string{"X-Forwarded-For": "198.51.100.7"}
	if status, _, h := k.RemoteDo(http.MethodPost, "/api/v1/auth/login", loginAdmin, "", other); status != http.StatusTooManyRequests || h.Get("Retry-After") != "900" {
		t.Fatalf("after 10 failures = %d, Retry-After %q", status, h.Get("Retry-After"))
	}
	login(t, k, "admin", testkit.Password)
}

// TestRemoteAdminSetting: turning allow_admin off takes effect at once, also
// on an open connection.
func TestRemoteAdminSetting(t *testing.T) {
	k := testkit.Start(t)
	secret := remoteLogin(t, k)
	role := func() string {
		var me struct{ User struct{ Role string } }
		_, body, _ := k.RemoteDo(http.MethodGet, "/api/v1/auth/me", "", secret, nil)
		_ = json.Unmarshal(body, &me)
		return me.User.Role
	}
	if _, status := dialRemote(t, k, "https://evil.example", secret); status != http.StatusForbidden {
		t.Fatalf("the WebSocket opens for another site: %d", status)
	}
	ws, _ := dialRemote(t, k, "https://"+testkit.RemoteHost, secret)
	if u := ws.read()["user"].(map[string]any); u["role"] != "admin" || role() != "admin" {
		t.Fatalf("hello user = %v", u)
	}
	if status, body := k.Do(http.MethodPatch, "/api/v1/settings", `{"remote":{"allow_admin":false}}`); status != http.StatusOK {
		t.Fatalf("settings = %d %s", status, body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := ws.c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusServiceRestart {
		t.Fatalf("the open connection: %v", err)
	}
	ws, _ = dialRemote(t, k, "https://"+testkit.RemoteHost, secret)
	if u := ws.read()["user"].(map[string]any); u["role"] != "user" || role() != "user" {
		t.Fatalf("hello user = %v", u)
	}
	if status, _, _ := k.RemoteDo(http.MethodPost, "/api/v1/areas", `{"name":"x"}`, secret, nil); status != http.StatusForbidden {
		t.Fatalf("an admin change = %d", status)
	}
	if status, _ := k.Do(http.MethodPost, "/api/v1/areas", `{"name":"x"}`); status != http.StatusCreated {
		t.Fatalf("the same on the LAN = %d", status)
	}
}

func TestRemoteToken(t *testing.T) {
	k := testkit.Start(t)
	var tok struct {
		Secret        string
		RemoteAllowed bool `json:"remote_allowed"`
	}
	if c := k.JSON(http.MethodPost, "/api/v1/tokens", `{"name":"away","remote_allowed":true}`, &tok); c != http.StatusCreated || !tok.RemoteAllowed {
		t.Fatalf("token = %d %+v", c, tok)
	}
	h := map[string]string{"Authorization": "Bearer " + tok.Secret, "Origin": ""}
	if status, _, _ := k.RemoteDo(http.MethodGet, "/api/v1/devices", "", "", h); status != http.StatusOK {
		t.Fatalf("remotely = %d", status)
	}
	ws, _ := dialRemote(t, k, "https://"+testkit.RemoteHost, "")
	ws.send(`{"id":1,"type":"auth","token":"` + tok.Secret + `"}`)
	if m := ws.read(); m["ok"] != true {
		t.Fatalf("auth = %v", m)
	}
}
