//go:build integration

package testkit_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/stavhadas/thin-ha/internal/httpapi"
	"github.com/stavhadas/thin-ha/internal/testkit"
)

func cookie(secret string) map[string]string {
	return map[string]string{"Cookie": testkit.SessionCookie + "=" + secret}
}

// secretOf returns the session cookie an answer sets.
func secretOf(t *testing.T, h http.Header) string {
	t.Helper()
	resp := http.Response{Header: h}
	for _, c := range resp.Cookies() {
		if c.Name == testkit.SessionCookie {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
				t.Fatalf("cookie = %+v", c)
			}
			return c.Value
		}
	}
	t.Fatalf("no session cookie in %v", h)
	return ""
}

func code(body []byte) string {
	var p struct{ Code string }
	_ = json.Unmarshal(body, &p)
	return p.Code
}

// login logs in and returns the cookie value.
func login(t *testing.T, k *testkit.Kit, username, password string) string {
	t.Helper()
	status, body, h := k.DoWith(http.MethodPost, "/api/v1/auth/login", `{"username":"`+username+`","password":"`+password+`"}`, testkit.Anonymous)
	if status != http.StatusOK {
		t.Fatalf("login %s = %d %s", username, status, body)
	}
	return secretOf(t, h)
}

// addUser creates a user with role "user" and returns their ID and cookie.
func addUser(t *testing.T, k *testkit.Kit, name string) (string, string) {
	t.Helper()
	var u struct{ ID string }
	if c := k.JSON(http.MethodPost, "/api/v1/users", `{"username":"`+name+`","password":"0123456789"}`, &u); c != http.StatusCreated {
		t.Fatalf("createUser = %d", c)
	}
	return u.ID, login(t, k, name, "0123456789")
}

// TestEveryRouteNeedsAuth is G-19: only the public list answers without a
// login, and admin routes refuse the user role (FR-61, FR-102).
func TestEveryRouteNeedsAuth(t *testing.T) {
	k := testkit.Start(t)
	_, user := addUser(t, k, "kid")
	public := map[string]bool{"GET /health": true, "POST /api/v1/auth/login": true, "GET /api/v1/onboarding": true,
		"POST /api/v1/onboarding/admin": true, "GET /api/v1/system/tls/ca.pem": true}
	for _, r := range k.API.Routes() {
		name := r.Method + " " + r.Path
		if r.Role == httpapi.RolePublic {
			if !public[name] {
				t.Errorf("%s is public but not on the list", name)
			}
			continue
		}
		if r.OwnAuth {
			continue // TestWebSocketAuth
		}
		path := strings.NewReplacer("{", "", "}", "").Replace(r.Path)
		for what, h := range map[string]map[string]string{"no login": testkit.Anonymous, "a bad cookie": cookie("nope"),
			"a bad token": {"Cookie": "", "Authorization": "Bearer thha_nope"}} {
			status, body, _ := k.DoWith(r.Method, path, "", h)
			if status != http.StatusUnauthorized || code(body) != "unauthenticated" {
				t.Errorf("%s with %s = %d %s", name, what, status, body)
			}
		}
		if r.Role == httpapi.RoleAdmin {
			if status, body, _ := k.DoWith(r.Method, path, "", cookie(user)); status != http.StatusForbidden || code(body) != "forbidden" {
				t.Errorf("%s as a user = %d %s", name, status, body)
			}
		}
	}
}

func TestOnboarding(t *testing.T) {
	k := testkit.StartFresh(t, testkit.Scenario)
	progress := func(want string) {
		t.Helper()
		var o struct {
			Admin    bool `json:"admin_created"`
			Location bool `json:"location_set"`
			Done     bool `json:"completed"`
		}
		k.JSON(http.MethodGet, "/api/v1/onboarding", "", &o)
		if got := strconv.FormatBool(o.Admin) + strconv.FormatBool(o.Location) + strconv.FormatBool(o.Done); got != want {
			t.Fatalf("progress = %s, want %s", got, want)
		}
	}
	progress("falsefalsefalse")
	// There are no default credentials.
	if status, _ := k.Do(http.MethodPost, "/api/v1/auth/login", `{"username":"admin","password":"admin"}`); status != http.StatusUnauthorized {
		t.Fatalf("login on a new hub = %d", status)
	}
	const admin = `{"username":"ana","display_name":"Ana","password":"correct horse","role":"user"}`
	if status, body, _ := k.DoWith(http.MethodPost, "/api/v1/onboarding/admin", admin, map[string]string{"Origin": "https://evil.example"}); status != http.StatusForbidden {
		t.Fatalf("admin from another site = %d %s", status, body)
	}
	for _, bad := range []string{`{"username":"ana","password":"short"}`, `{"username":"Ana!","password":"correct horse"}`, `{}`, `[`} {
		if status, _ := k.Do(http.MethodPost, "/api/v1/onboarding/admin", bad); status != http.StatusBadRequest {
			t.Errorf("%s = %d", bad, status)
		}
	}
	if status, _ := k.Do(http.MethodPost, "/api/v1/onboarding/location", `{"latitude":1,"longitude":2,"timezone":"UTC"}`); status != http.StatusUnauthorized {
		t.Fatalf("location without a login = %d", status)
	}
	status, body, h := k.DoWith(http.MethodPost, "/api/v1/onboarding/admin", admin, testkit.Anonymous)
	if status != http.StatusCreated || !strings.Contains(string(body), `"role":"admin"`) {
		t.Fatalf("admin = %d %s", status, body)
	}
	k.Cookie = secretOf(t, h)
	progress("truefalsefalse")
	if status, body, _ := k.DoWith(http.MethodPost, "/api/v1/onboarding/admin", admin, testkit.Anonymous); status != http.StatusForbidden || code(body) != "forbidden" {
		t.Fatalf("a second first admin = %d %s", status, body)
	}
	if status, _ := k.Do(http.MethodPost, "/api/v1/onboarding/location", `{"latitude":32.1,"longitude":34.8,"timezone":"Mars/Base"}`); status != http.StatusBadRequest {
		t.Fatalf("bad timezone = %d", status)
	}
	if status, _ := k.Do(http.MethodPost, "/api/v1/onboarding/location", `{"timezone":"UTC"}`); status != http.StatusBadRequest {
		t.Fatalf("no position = %d", status)
	}
	if status, body := k.Do(http.MethodPost, "/api/v1/onboarding/location", `{"latitude":32.1,"longitude":34.8,"timezone":"Asia/Jerusalem"}`); status != http.StatusNoContent {
		t.Fatalf("location = %d %s", status, body)
	}
	progress("truetruefalse")
	if _, body := k.Get("/api/v1/settings"); !strings.Contains(string(body), "Asia/Jerusalem") {
		t.Fatalf("settings = %s", body)
	}
	if status, _ := k.Do(http.MethodPost, "/api/v1/onboarding/complete", ""); status != http.StatusNoContent {
		t.Fatalf("complete = %d", status)
	}
	progress("truetruetrue")
	for _, path := range []string{"admin", "location", "complete"} {
		body := map[string]string{"admin": admin, "location": `{"latitude":1,"longitude":2,"timezone":"UTC"}`}[path]
		if status, out := k.Do(http.MethodPost, "/api/v1/onboarding/"+path, body); status != http.StatusForbidden || code(out) != "onboarding_completed" {
			t.Errorf("%s after completing = %d %s", path, status, out)
		}
	}
}

func TestCrossSiteRequests(t *testing.T) {
	k := testkit.Start(t)
	post := func(h map[string]string) int {
		status, _, _ := k.DoWith(http.MethodPost, "/api/v1/areas", `{"name":"Den"}`, h)
		return status
	}
	for _, c := range []struct {
		name   string
		header map[string]string
		want   int
	}{
		{"own origin", nil, http.StatusCreated},
		{"same-origin fetch", map[string]string{"Origin": "", "Sec-Fetch-Site": "same-origin"}, http.StatusCreated},
		{"another origin", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"opaque origin", map[string]string{"Origin": "null"}, http.StatusForbidden},
		{"same-site fetch", map[string]string{"Origin": "", "Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{"no header", map[string]string{"Origin": ""}, http.StatusForbidden},
	} {
		if got := post(c.header); got != c.want {
			t.Errorf("%s = %d, want %d", c.name, got, c.want)
		}
	}
	if status, _, _ := k.DoWith(http.MethodPost, "/api/v1/auth/login", `{"username":"admin","password":"`+testkit.Password+`"}`,
		map[string]string{"Origin": "https://evil.example"}); status != http.StatusForbidden {
		t.Errorf("login from another site = %d", status)
	}
	if status, _, _ := k.DoWith(http.MethodGet, "/api/v1/areas", "", map[string]string{"Origin": ""}); status != http.StatusOK {
		t.Errorf("reading needs no origin: %d", status)
	}
}

// TestBruteForce is FR-65: ten failures, then 429 for 15 minutes.
func TestBruteForce(t *testing.T) {
	k := testkit.Start(t)
	guess := func(password string) (int, string) {
		status, _, h := k.DoWith(http.MethodPost, "/api/v1/auth/login", `{"username":"admin","password":"`+password+`"}`, testkit.Anonymous)
		return status, h.Get("Retry-After")
	}
	for i := range 10 {
		if status, _ := guess("wrong"); status != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i+1, status)
		}
	}
	if status, retry := guess(testkit.Password); status != http.StatusTooManyRequests || retry != "900" {
		t.Fatalf("attempt 11 = %d, Retry-After %q", status, retry)
	}
	// Who is logged in already isn't affected.
	if status, _ := k.Get("/api/v1/auth/me"); status != http.StatusOK {
		t.Fatalf("me = %d", status)
	}
	k.Clock.Advance(15 * time.Minute)
	if status, _ := guess(testkit.Password); status != http.StatusOK {
		t.Fatalf("after the lockout = %d", status)
	}
}

func TestUsersSessionsAndPasswords(t *testing.T) {
	k := testkit.Start(t)
	kid, kidCookie := addUser(t, k, "kid")
	as := func(method, path, body string) (int, []byte) {
		status, out, _ := k.DoWith(method, path, body, cookie(kidCookie))
		return status, out
	}
	var me struct{ User struct{ ID, Role string } }
	k.JSON(http.MethodGet, "/api/v1/auth/me", "", &me)
	admin := me.User.ID

	if status, body := k.Do(http.MethodPost, "/api/v1/users", `{"username":"kid","password":"0123456789"}`); status != http.StatusConflict || code(body) != "username_taken" {
		t.Errorf("duplicate = %d %s", status, body)
	}
	for _, bad := range []string{`{"username":"x","password":"0123456789","role":"root"}`, `{"username":"x","password":"short"}`,
		`{"username":"x","password":"0123456789","display_name":"` + strings.Repeat("x", 101) + `"}`, `{"nope":1}`} {
		if status, _ := k.Do(http.MethodPost, "/api/v1/users", bad); status != http.StatusBadRequest {
			t.Errorf("%s = %d", bad, status)
		}
	}
	if status, body := k.Do(http.MethodPatch, "/api/v1/users/"+admin, `{"role":"user"}`); status != http.StatusConflict || code(body) != "last_admin" {
		t.Errorf("demoting the last admin = %d %s", status, body)
	}
	if status, body := k.Do(http.MethodDelete, "/api/v1/users/"+admin, ""); status != http.StatusConflict || code(body) != "last_admin" {
		t.Errorf("deleting the last admin = %d %s", status, body)
	}
	if status, body := k.Do(http.MethodPatch, "/api/v1/users/"+kid, `{"display_name":"Kid"}`); status != http.StatusOK || !strings.Contains(string(body), `"Kid"`) {
		t.Errorf("rename = %d %s", status, body)
	}
	if status, _ := k.Do(http.MethodPatch, "/api/v1/users/"+kid, `{"role":"root"}`); status != http.StatusBadRequest {
		t.Errorf("bad role = %d", status)
	}
	if _, body := k.Get("/api/v1/users"); strings.Contains(string(body), "argon2") || !strings.Contains(string(body), `"kid"`) {
		t.Errorf("users = %s", body)
	}

	// Users see and end their own sessions only.
	var list struct {
		Sessions []struct {
			ID      string
			Current bool
		}
	}
	k.JSON(http.MethodGet, "/api/v1/auth/sessions", "", &list)
	if len(list.Sessions) != 1 || !list.Sessions[0].Current {
		t.Fatalf("sessions = %+v", list)
	}
	adminSession := list.Sessions[0].ID
	if status, _ := as(http.MethodGet, "/api/v1/auth/sessions?user_id="+admin, ""); status != http.StatusForbidden {
		t.Errorf("another user's sessions = %d", status)
	}
	for _, id := range []string{adminSession, "ses_00000000000000000000000000"} {
		if status, _ := as(http.MethodDelete, "/api/v1/auth/sessions/"+id, ""); status != http.StatusForbidden {
			t.Errorf("ending another user's session = %d", status)
		}
	}
	if status, _ := k.Do(http.MethodDelete, "/api/v1/auth/sessions/ses_00000000000000000000000000", ""); status != http.StatusNotFound {
		t.Errorf("unknown session = %d", status)
	}

	// Passwords.
	path := "/api/v1/users/" + kid + "/password"
	if status, body := as(http.MethodPost, path, `{"new_password":"abcdefghij"}`); status != http.StatusBadRequest {
		t.Errorf("without the current password = %d %s", status, body)
	}
	if status, _ := as(http.MethodPost, "/api/v1/users/"+admin+"/password", `{"new_password":"abcdefghij"}`); status != http.StatusForbidden {
		t.Errorf("another user's password = %d", status)
	}
	other := login(t, k, "kid", "0123456789")
	if status, body := as(http.MethodPost, path, `{"current_password":"0123456789","new_password":"abcdefghij"}`); status != http.StatusNoContent {
		t.Fatalf("change = %d %s", status, body)
	}
	if status, _ := as(http.MethodGet, "/api/v1/auth/me", ""); status != http.StatusOK {
		t.Errorf("the session that changed the password ended")
	}
	if status, _, _ := k.DoWith(http.MethodGet, "/api/v1/auth/me", "", cookie(other)); status != http.StatusUnauthorized {
		t.Errorf("the other session survived")
	}
	if status, _ := k.Do(http.MethodPost, path, `{"new_password":"set by admin"}`); status != http.StatusNoContent {
		t.Errorf("reset by an admin = %d", status)
	}
	kidCookie = login(t, k, "kid", "set by admin")

	// Logging out ends the session and clears the cookie.
	status, _, h := k.DoWith(http.MethodPost, "/api/v1/auth/logout", "", cookie(kidCookie))
	if status != http.StatusNoContent || secretOf(t, h) != "" {
		t.Errorf("logout = %d %v", status, h)
	}
	if status, _ := as(http.MethodGet, "/api/v1/auth/me", ""); status != http.StatusUnauthorized {
		t.Errorf("after logout = %d", status)
	}
	kidCookie = login(t, k, "kid", "set by admin")
	if status, _ := k.Do(http.MethodDelete, "/api/v1/users/"+kid, ""); status != http.StatusNoContent {
		t.Errorf("delete = %d", status)
	}
	if status, _ := as(http.MethodGet, "/api/v1/auth/me", ""); status != http.StatusUnauthorized {
		t.Errorf("a deleted user's session = %d", status)
	}
}

func TestAPITokens(t *testing.T) {
	k := testkit.Start(t)
	kid, _ := addUser(t, k, "kid")
	create := func(body string) (id, secret string) {
		t.Helper()
		var tok struct{ ID, Secret string }
		if c := k.JSON(http.MethodPost, "/api/v1/tokens", body, &tok); c != http.StatusCreated {
			t.Fatalf("create = %d", c)
		}
		return tok.ID, tok.Secret
	}
	bearer := func(secret string) map[string]string {
		return map[string]string{"Cookie": "", "Origin": "", "Authorization": "Bearer " + secret}
	}
	id, secret := create(`{"name":"Node-RED"}`)
	// A token needs no Origin: no browser sends it by itself.
	if status, body, _ := k.DoWith(http.MethodPost, "/api/v1/areas", `{"name":"Den"}`, bearer(secret)); status != http.StatusCreated {
		t.Fatalf("with a token = %d %s", status, body)
	}
	_, kidToken := create(`{"name":"Kid's","user_id":"` + kid + `"}`)
	if status, _, _ := k.DoWith(http.MethodPost, "/api/v1/areas", `{"name":"Den"}`, bearer(kidToken)); status != http.StatusForbidden {
		t.Fatalf("a user's token on an admin route = %d", status)
	}
	if _, body := k.Get("/api/v1/tokens"); strings.Contains(string(body), secret) || !strings.Contains(string(body), "Node-RED") {
		t.Fatalf("tokens = %s", body)
	}
	for _, bad := range []string{`{"name":" "}`, `{"name":"x","user_id":"usr_00000000000000000000000000"}`, `{}`, `[]`} {
		if status, _ := k.Do(http.MethodPost, "/api/v1/tokens", bad); status != http.StatusBadRequest {
			t.Errorf("%s = %d", bad, status)
		}
	}
	if status, _, _ := k.DoWith(http.MethodPost, "/api/v1/auth/logout", "", bearer(secret)); status != http.StatusNoContent {
		t.Errorf("logout with a token = %d", status)
	}
	if status, _ := k.Do(http.MethodDelete, "/api/v1/tokens/"+id, ""); status != http.StatusNoContent {
		t.Fatalf("revoke = %d", status)
	}
	if status, _, _ := k.DoWith(http.MethodGet, "/api/v1/areas", "", bearer(secret)); status != http.StatusUnauthorized {
		t.Fatalf("a revoked token = %d", status)
	}
	if status, _ := k.Do(http.MethodDelete, "/api/v1/tokens/"+id, ""); status != http.StatusNotFound {
		t.Fatalf("revoking twice = %d", status)
	}
}

func TestWebSocketAuth(t *testing.T) {
	k := testkit.Start(t)
	kid, kidCookie := addUser(t, k, "kid")
	asCookie := func(secret string) http.Header {
		return http.Header{"Cookie": {testkit.SessionCookie + "=" + secret}}
	}
	role := func(w *wsClient) any {
		t.Helper()
		hello := w.until(func(m map[string]any) bool { return m["type"] == "hello" })
		return hello["user"].(map[string]any)["role"]
	}

	if c := closeCode(t, dialAs(t, k, asCookie("nope"))); c != 4401 {
		t.Errorf("a bad cookie closes with %d", c)
	}

	// An API token in the first message.
	var tok struct{ ID, Secret string }
	k.JSON(http.MethodPost, "/api/v1/tokens", `{"name":"script","user_id":"`+kid+`"}`, &tok)
	w := dialAs(t, k, nil)
	w.send(`{"id":1,"type":"subscribe_states"}`)
	if m := w.read(); m["ok"] != false || m["error"].(map[string]any)["code"] != "unauthenticated" {
		t.Errorf("before auth = %v", m)
	}
	w.send(`{"id":2,"type":"auth","token":"` + tok.Secret + `"}`)
	if m := w.until(result(2)); m["ok"] != true {
		t.Errorf("auth = %v", m)
	}
	if r := role(w); r != "user" {
		t.Errorf("role = %v", r)
	}
	w.send(`{"id":3,"type":"permit_join","seconds":10}`)
	if m := w.until(result(3)); m["ok"] != false || m["error"].(map[string]any)["code"] != "forbidden" {
		t.Errorf("an admin action as a user = %v", m)
	}
	k.Do(http.MethodDelete, "/api/v1/tokens/"+tok.ID, "")
	if c := closeCode(t, w); c != 4403 {
		t.Errorf("a revoked token closes with %d", c)
	}

	w = dialAs(t, k, nil)
	w.send(`{"id":1,"type":"auth","token":"thha_nope"}`)
	if m := w.read(); m["ok"] != false {
		t.Errorf("bad token = %v", m)
	}
	if c := closeCode(t, w); c != 4401 {
		t.Errorf("a bad token closes with %d", c)
	}

	// No auth message within 5 s.
	w = dialAs(t, k, nil)
	w.send(`{"id":1,"type":"ping"}`)
	w.read() // the server is up and waiting
	k.Clock.Advance(5 * time.Second)
	if c := closeCode(t, w); c != 4401 {
		t.Errorf("no auth closes with %d", c)
	}

	// A role change makes the client connect again; deleting the user ends it.
	w = dialAs(t, k, asCookie(kidCookie))
	if r := role(w); r != "user" {
		t.Errorf("role = %v", r)
	}
	k.Do(http.MethodPatch, "/api/v1/users/"+kid, `{"role":"admin"}`)
	if c := closeCode(t, w); c != websocket.StatusServiceRestart {
		t.Errorf("a role change closes with %d", c)
	}
	w = dialAs(t, k, asCookie(kidCookie))
	if r := role(w); r != "admin" {
		t.Errorf("new role = %v", r)
	}
	k.Do(http.MethodDelete, "/api/v1/users/"+kid, "")
	if c := closeCode(t, w); c != 4403 {
		t.Errorf("deleting the user closes with %d", c)
	}

	// Another site can't open the socket with the cookie.
	h := asCookie(k.Cookie)
	h.Set("Origin", "https://evil.example")
	_, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(k.URL, "http")+"/api/v1/ws", &websocket.DialOptions{HTTPHeader: h})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("a cross-site socket = %v", err)
	}
}

// TestLogbookNamesTheUser: commands carry who sent them.
func TestLogbookNamesTheUser(t *testing.T) {
	k := testkit.Start(t)
	k.Ready(1)
	const light = "light.0x00124b0000000001_light"
	if status, body := k.Do(http.MethodPost, "/api/v1/entities/"+light+"/command", `{"command":"turn_on"}`); status != http.StatusAccepted {
		t.Fatalf("command = %d %s", status, body)
	}
	k.FlushHistory("the command in the logbook", func() bool {
		_, body := k.Get("/api/v1/logbook")
		return strings.Contains(string(body), " by admin")
	})
}
