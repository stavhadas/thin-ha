package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
)

// syncBuffer is a log sink safe for the core's goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type core struct {
	t    *testing.T
	url  string
	logs *syncBuffer
	auth []*http.Cookie // the admin's session, created on first use
}

// startCore runs serve until the test ends.
func startCore(t *testing.T, cfg config) *core {
	t.Helper()
	ln := listen(t)
	logs := &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, cfg, slog.New(slog.NewJSONHandler(logs, nil))) }()
	t.Cleanup(func() {
		http.DefaultClient.CloseIdleConnections()
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v\nlogs: %s", err, logs)
		}
	})
	return &core{t: t, url: "http://" + ln.Addr().String(), logs: logs}
}

func (c *core) get(path string) (int, string) {
	c.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, c.url+path, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	if c.auth == nil {
		c.onboard()
	}
	for _, ck := range c.auth {
		req.AddCookie(ck)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// onboard creates the first admin and keeps their session cookie.
func (c *core) onboard() {
	c.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, c.url+"/api/v1/onboarding/admin",
		strings.NewReader(`{"username":"ana","password":"correct horse"}`))
	if err != nil {
		c.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		c.t.Fatalf("creating the admin = %d", resp.StatusCode)
	}
	c.auth = resp.Cookies()
}

// eventually polls get(path) until the body contains want.
func (c *core) eventually(path, want string) string {
	c.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		code, body := c.get(path)
		if code == http.StatusOK && strings.Contains(body, want) {
			return body
		}
		if time.Now().After(deadline) {
			c.t.Fatalf("GET %s = %d %s, want %q\nlogs: %s", path, code, body, want, c.logs)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestServeSimulatorStack(t *testing.T) {
	data := t.TempDir()
	rule := `[{"version":1,"name":"r","triggers":[{"type":"state","entity":"light.0x00124b0000000001_light","to":"on"}],
	 "actions":[{"type":"command","entity":"light.0x00124b0000000001_light","command":"turn_off"}]},
	 {"version":1,"name":"later","triggers":[{"type":"time","at":"7am"}],"actions":[{"type":"command","entity":"a.b","command":"x"}]}]`
	if err := os.WriteFile(filepath.Join(data, legacyAutomations), []byte(rule), 0o600); err != nil {
		t.Fatal(err)
	}
	c := startCore(t, config{mqttAddr: "127.0.0.1:0", simFile: "../../sim/scenarios/one-light.json", dataDir: data})
	c.eventually("/api/v1/entities", "light.0x00124b0000000001_light")
	c.eventually("/api/v1/zigbee", `"ready"`)
	if _, err := os.Stat(filepath.Join(data, "db", "thin-ha.db")); err != nil {
		t.Fatal(err)
	}
	// The M1 rule file is imported once: the valid rule is saved, the
	// other skipped, and the file renamed.
	c.eventually("/api/v1/automations", `"name":"r"`)
	logs := c.logs.String()
	if !strings.Contains(logs, `"imported":1`) || !strings.Contains(logs, `"skipped":1`) || !strings.Contains(logs, "automation not imported") {
		t.Fatalf("logs: %s", logs)
	}
	if _, err := os.Stat(filepath.Join(data, legacyAutomations+".imported")); err != nil {
		t.Fatal(err)
	}
}

func TestServeSupervisesZ2M(t *testing.T) {
	data := t.TempDir()
	c := startCore(t, config{mqttAddr: "127.0.0.1:0", dataDir: data,
		z2mDir: filepath.Join(data, "no-z2m"), node: "node"})
	// Without Z2M installed the hub still serves and says why Zigbee is down.
	c.eventually("/api/v1/zigbee", "z2m_not_installed")
	if code, _ := c.get("/health"); code != http.StatusOK {
		t.Fatalf("/health = %d", code)
	}
}

func TestServeBrokenAutomationsFile(t *testing.T) {
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, legacyAutomations), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := startCore(t, config{mqttAddr: "127.0.0.1:0", simFile: "../../sim/scenarios/one-light.json", dataDir: data})
	c.eventually("/health", "ok")
	if !strings.Contains(c.logs.String(), "automations file not imported") {
		t.Fatalf("logs: %s", c.logs)
	}
}

func TestSdNotify(t *testing.T) {
	t.Setenv("NOTIFY_SOCKET", "")
	if err := sdNotify("READY=1"); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" {
		t.Skip("unixgram sockets need Linux")
	}
	dir, err := os.MkdirTemp("", "sd") // short: socket paths are limited to 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "notify")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	t.Setenv("NOTIFY_SOCKET", sock)
	if err := sdNotify("READY=1"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil || string(buf[:n]) != "READY=1" {
		t.Fatalf("read %q, %v", buf[:n], err)
	}

	// The watchdog pings at once, then every interval, until cancelled.
	clk := clock.NewFake(time.Unix(0, 0))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- watchdog(ctx, clk, 15*time.Second) }()
	for range 2 {
		n, err := conn.Read(buf)
		if err != nil || string(buf[:n]) != "WATCHDOG=1" {
			t.Fatalf("read %q, %v", buf[:n], err)
		}
		for clk.Pending() == 0 {
			time.Sleep(time.Millisecond)
		}
		clk.Advance(15 * time.Second)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	t.Setenv("NOTIFY_SOCKET", filepath.Join(dir, "missing"))
	if err := sdNotify("READY=1"); err == nil {
		t.Fatal("want an error for a missing socket")
	}
	if err := watchdog(context.Background(), clk, time.Second); err == nil {
		t.Fatal("watchdog must fail when systemd is unreachable")
	}
	t.Setenv("NOTIFY_SOCKET", "@thin-ha-test-abstract")
	_ = sdNotify("READY=1") // nobody listens; only the abstract-name path is exercised
}

func TestWatchdogInterval(t *testing.T) {
	cases := []struct {
		usec, pid string
		want      time.Duration
	}{
		{"", "", 0},
		{"junk", "", 0},
		{"30000000", "", 15 * time.Second},
		{"30000000", "1", 0},
	}
	for _, c := range cases {
		t.Setenv("WATCHDOG_USEC", c.usec)
		t.Setenv("WATCHDOG_PID", c.pid)
		if got := watchdogInterval(); got != c.want {
			t.Errorf("usec=%q pid=%q: %v, want %v", c.usec, c.pid, got, c.want)
		}
	}
}

func TestReleaseDir(t *testing.T) {
	if releaseDir() == "" {
		t.Fatal("empty release dir")
	}
}
