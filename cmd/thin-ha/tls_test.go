package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

type answer struct {
	status, proto int
	location      string
	cookies       []*http.Cookie
}

// TestServeHTTPS is FR-64: HTTPS with the hub's own certificate, plain HTTP
// that redirects until the settings allow it, and the Secure cookie.
func TestServeHTTPS(t *testing.T) {
	https := listen(t)
	_, port, _ := net.SplitHostPort(https.Addr().String())
	c := startCore(t, config{https: https, mqttAddr: "127.0.0.1:0", simFile: "../../sim/scenarios/one-light.json", dataDir: t.TempDir()})
	pool := x509.NewCertPool()
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "thin-ha.local", MinVersion: tls.VersionTLS12}, ForceAttemptHTTP2: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var cookies []*http.Cookie
	do := func(method, url, body string) (answer, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), method, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for _, ck := range cookies {
			req.AddCookie(ck)
		}
		req.Header.Set("Origin", strings.Join(strings.SplitN(url, "/", 4)[:3], "/"))
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return answer{resp.StatusCode, resp.ProtoMajor, resp.Header.Get("Location"), resp.Cookies()}, string(b)
	}

	secure := "https://127.0.0.1:" + port
	if resp, _ := do(http.MethodGet, c.url+"/health", ""); resp.status != http.StatusOK {
		t.Fatalf("/health over HTTP = %d", resp.status)
	}
	resp, _ := do(http.MethodPost, c.url+"/api/v1/auth/login?x=1", "{}")
	if resp.status != http.StatusPermanentRedirect || resp.location != secure+"/api/v1/auth/login?x=1" {
		t.Fatalf("over HTTP = %d to %q", resp.status, resp.location)
	}

	// Trust the hub as a phone does: with the CA it serves.
	insecure := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // fetching the CA before trusting it
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, secure+"/api/v1/system/tls/ca.pem", nil)
	caResp, err := insecure.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := io.ReadAll(caResp.Body)
	_ = caResp.Body.Close()
	if !pool.AppendCertsFromPEM(ca) {
		t.Fatalf("no CA: %s", ca)
	}

	resp, body := do(http.MethodPost, secure+"/api/v1/onboarding/admin", `{"username":"ana","password":"correct horse"}`)
	if resp.status != http.StatusCreated || resp.proto != 2 {
		t.Fatalf("admin = %d %s (HTTP/%d)", resp.status, body, resp.proto)
	}
	cookies = resp.cookies
	if len(cookies) != 1 || cookies[0].Name != "thinha_session" || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookies = %v", cookies)
	}

	// The setting takes effect at once, both ways.
	for on, want := range map[string]int{"true": http.StatusOK, "false": http.StatusPermanentRedirect} {
		if resp, body := do(http.MethodPatch, secure+"/api/v1/settings", `{"network":{"http_enabled":`+on+`}}`); resp.status != http.StatusOK {
			t.Fatalf("settings = %d %s", resp.status, body)
		}
		if resp, _ := do(http.MethodGet, c.url+"/api/v1/onboarding", ""); resp.status != want {
			t.Errorf("http_enabled %s: HTTP = %d, want %d", on, resp.status, want)
		}
	}
	if logs := c.logs.String(); strings.Contains(logs, "correct horse") || strings.Contains(logs, cookies[0].Value) {
		t.Error("a secret is in the logs")
	}
}

func TestServeHTTPSBadAddress(t *testing.T) {
	var errOut bytes.Buffer
	if code := run(context.Background(), []string{"serve", "--http", "127.0.0.1:0", "--https", "nope"}, io.Discard, &errOut); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
}

func TestResetPassword(t *testing.T) {
	defer func(f func() bool) { isRoot = f }(isRoot)
	isRoot = func() bool { return false }
	dir := t.TempDir()
	c := startCore(t, config{mqttAddr: "127.0.0.1:0", simFile: "../../sim/scenarios/one-light.json", dataDir: dir})
	c.onboard() // user "ana"
	reset := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := run(context.Background(), append([]string{"reset-password"}, args...), &out, &errOut)
		return code, out.String(), errOut.String()
	}
	for want, args := range map[string][]string{
		"Usage": {"--data", dir}, "no user": {"--data", dir, "ben"}, "no hub database": {"--data", t.TempDir(), "ana"},
		"flag provided": {"--nope"},
	} {
		if code, _, errOut := reset(args...); code == 0 || !strings.Contains(errOut, want) {
			t.Errorf("%v = %d %q, want %q", args, code, errOut, want)
		}
	}
	code, out, errOut := reset("--data", dir, "ana")
	if code != 0 {
		t.Fatalf("%d %s", code, errOut)
	}
	_, rest, _ := strings.Cut(out, "New password for ana: ")
	password, _, _ := strings.Cut(rest, "\n")
	login := func(pw string) int {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, c.url+"/api/v1/auth/login",
			strings.NewReader(`{"username":"ana","password":"`+pw+`"}`))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := login("correct horse"); got != http.StatusUnauthorized {
		t.Errorf("the old password = %d", got)
	}
	if got := login(password); got != http.StatusOK {
		t.Errorf("the new password %q = %d", password, got)
	}
	isRoot = func() bool { return true }
	if code, _, errOut := reset("--data", dir, "ana"); code != 1 || !strings.Contains(errOut, "sudo -u thinha") {
		t.Errorf("as root = %d %q", code, errOut)
	}
}
