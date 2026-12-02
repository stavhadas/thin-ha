package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestRunCommands(t *testing.T) {
	tests := []struct {
		args       []string
		code       int
		stdout     string
		stderrPart string
	}{
		{args: nil, code: 2, stderrPart: "Usage: thin-ha"},
		{args: []string{"version"}, code: 0, stdout: "thin-ha "},
		{args: []string{"--version"}, code: 0, stdout: "thin-ha "},
		{args: []string{"help"}, code: 0, stdout: "Usage: thin-ha"},
		{args: []string{"bogus"}, code: 2, stderrPart: `unknown command "bogus"`},
		{args: []string{"serve", "--no-such-flag"}, code: 2, stderrPart: "flag provided but not defined"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := run(context.Background(), tt.args, &out, &errOut)
			if code != tt.code {
				t.Fatalf("exit code = %d, want %d (stderr %q)", code, tt.code, errOut.String())
			}
			if !strings.HasPrefix(out.String(), tt.stdout) {
				t.Errorf("stdout = %q, want prefix %q", out.String(), tt.stdout)
			}
			if !strings.Contains(errOut.String(), tt.stderrPart) {
				t.Errorf("stderr = %q, want it to contain %q", errOut.String(), tt.stderrPart)
			}
		})
	}
}

func TestServeAnswersHealthAndStops(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, slog.New(slog.DiscardHandler)) }()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var body struct{ Status string }
	err = json.NewDecoder(resp.Body).Decode(&body)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || body.Status != "ok" {
		t.Fatalf("GET /health = %d %+v (err %v)", resp.StatusCode, body, err)
	}
	http.DefaultClient.CloseIdleConnections()

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve returned %v after cancel", err)
	}
}

func TestRunServeBadAddress(t *testing.T) {
	var errOut bytes.Buffer
	if code := run(context.Background(), []string{"serve", "--http", "not-an-address"}, io.Discard, &errOut); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "cannot listen") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}
