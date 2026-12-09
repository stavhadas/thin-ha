//go:build integration

package testkit_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/testkit"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const wait = 2 * time.Second

func TestCoreWithSimulator(t *testing.T) {
	k := testkit.Start(t)

	code, body := k.Get("/health")
	var health struct {
		Status  string `json:"status"`
		UptimeS int    `json:"uptime_s"`
	}
	if err := json.Unmarshal(body, &health); err != nil || code != http.StatusOK || health.Status != "ok" {
		t.Fatalf("GET /health = %d %s", code, body)
	}

	// The fake clock drives uptime.
	k.Clock.Advance(90 * time.Second)
	_, body = k.Get("/health")
	if err := json.Unmarshal(body, &health); err != nil || health.UptimeS != 90 {
		t.Fatalf("uptime after 90 s = %s", body)
	}

	if got := string(k.WaitTopic("thinha/z2m/bridge/state", wait)); got != `{"state":"online"}` {
		t.Fatalf("bridge/state = %s", got)
	}

	var devices []struct {
		IEEE string `json:"ieee_address"`
	}
	if err := json.Unmarshal(k.WaitTopic("thinha/z2m/bridge/devices", wait), &devices); err != nil || len(devices) != 1 {
		t.Fatalf("bridge/devices: %d devices (err %v)", len(devices), err)
	}

	// A /set round-trip through the broker: the sim applies it and reports the new state.
	states := k.Messages("thinha/z2m/0x00124b0000000001")
	k.Publish("thinha/z2m/0x00124b0000000001/set", `{"state":"ON","brightness":10}`)
	var state struct {
		State      string `json:"state"`
		Brightness int    `json:"brightness"`
	}
	if err := json.Unmarshal(k.Next(states, wait).Payload, &state); err != nil || state.State != "ON" || state.Brightness != 10 {
		t.Fatalf("state after set = %+v (err %v)", state, err)
	}

	rec := k.Sim.Received()
	if len(rec) != 1 || !rec[0].At.Equal(testkit.Epoch.Add(90*time.Second)) {
		t.Fatalf("received = %+v", rec)
	}
}
