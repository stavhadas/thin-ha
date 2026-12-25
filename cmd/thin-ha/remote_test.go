package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stavhadas/thin-ha/sim/tailscale"
)

func (c *core) send(method, url, host, body string) int {
	c.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, url, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	for _, ck := range c.auth {
		req.AddCookie(ck)
	}
	req.Header.Set("Origin", c.url)
	if host != "" {
		req.Host = host
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// TestServeRemote checks the wiring of remote access with the simulated
// Tailscale: the remote listener is there only while it is on.
func TestServeRemote(t *testing.T) {
	ln := listen(t)
	addr := ln.Addr().String()
	_ = ln.Close()
	remote := "http://" + addr
	c := startCore(t, config{mqttAddr: "127.0.0.1:0", simFile: "../../sim/scenarios/one-light.json", dataDir: t.TempDir(), remote: addr})
	c.eventually("/api/v1/remote", `"status":"off"`)
	if code := c.send(http.MethodGet, remote+"/health", tailscale.Host, ""); code != 0 {
		t.Fatalf("the remote listener is open: %d", code)
	}
	if code := c.send(http.MethodPost, c.url+"/api/v1/onboarding/complete", "", ""); code != http.StatusNoContent {
		t.Fatalf("onboarding = %d", code)
	}
	if code := c.send(http.MethodPatch, c.url+"/api/v1/remote", "", `{"mode":"public"}`); code != http.StatusOK {
		t.Fatalf("turning it on = %d", code)
	}
	c.eventually("/api/v1/remote", `"status":"online"`)
	for host, want := range map[string]int{tailscale.Host: http.StatusOK, "thin-ha.local": http.StatusMisdirectedRequest} {
		if code := c.send(http.MethodGet, remote+"/health", host, ""); code != want {
			t.Errorf("/health for %s = %d, want %d", host, code, want)
		}
	}
	if code := c.send(http.MethodGet, remote+"/api/v1/onboarding", tailscale.Host, ""); code != http.StatusNotFound {
		t.Errorf("onboarding from outside = %d", code)
	}
	if strings.Contains(c.logs.String(), "login.tailscale.com") {
		t.Error("a sign-in link is in the log")
	}
	if code := c.send(http.MethodPatch, c.url+"/api/v1/remote", "", `{"mode":"off"}`); code != http.StatusOK {
		t.Fatalf("turning it off = %d", code)
	}
	c.eventually("/api/v1/remote", `"status":"off"`)
	if code := c.send(http.MethodGet, remote+"/health", tailscale.Host, ""); code != 0 {
		t.Errorf("the remote listener is still open: %d", code)
	}
}

func TestRemoteAddress(t *testing.T) {
	var errOut bytes.Buffer
	if code := run(context.Background(), []string{"serve", "--remote", "0.0.0.0:8443"}, io.Discard, &errOut); code != 2 || !strings.Contains(errOut.String(), "loopback") {
		t.Errorf("exit code %d, %s", code, errOut.String())
	}
	t.Setenv("RUNTIME_DIRECTORY", "")
	if d := runtimeDir("/data"); d != "/data" {
		t.Errorf("without systemd = %s", d)
	}
	t.Setenv("RUNTIME_DIRECTORY", "/run/thin-ha")
	if d := runtimeDir("/data"); d != "/run/thin-ha" {
		t.Errorf("with systemd = %s", d)
	}
}
