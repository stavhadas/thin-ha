//go:build integration

package testkit_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/automation"
	"github.com/stavhadas/thin-ha/internal/testkit"
)

// The latency proxies (testing.md §7) run in-process against the
// simulator and measure real time. bench/latency-command and
// bench/latency-automation run them with THIN_HA_BENCH_N=1000 and read the
// p95 from THIN_HA_BENCH_OUT; the integration suite runs a short version.

func benchN() int {
	if n, err := strconv.Atoi(os.Getenv("THIN_HA_BENCH_N")); err == nil && n > 0 {
		return n
	}
	return 100
}

// report checks the p95 against target and writes it for the bench script.
func report(t *testing.T, id string, samples []time.Duration, target time.Duration) {
	t.Helper()
	slices.Sort(samples)
	p95 := samples[(len(samples)*95+99)/100-1]
	ms := float64(p95.Microseconds()) / 1000
	t.Logf("%s p95 = %.2f ms over %d samples (max %s)", id, ms, len(samples), samples[len(samples)-1])
	if out := os.Getenv("THIN_HA_BENCH_OUT"); out != "" {
		line := fmt.Sprintf("%s %.2f\n", id, ms)
		if err := os.WriteFile(out, []byte(line), 0o600); err != nil { //nolint:gosec // the path comes from the bench script
			t.Fatal(err)
		}
	}
	if p95 > target {
		t.Errorf("%s p95 %s is over the target %s", id, p95, target)
	}
}

// TestLatencyCommand is the G-05 proxy: a WebSocket command until its
// <ieee>/set frame reaches the broker, where Z2M reads it (arch §8.3).
func TestLatencyCommand(t *testing.T) {
	k := testkit.Start(t)
	k.Ready(1)
	k.WaitState(light, "off")
	sets := k.Messages("thinha/z2m/" + bulb + "/set")
	ws := dial(t, k)
	ws.until(func(m map[string]any) bool { return m["type"] == "hello" })

	n := benchN()
	samples := make([]time.Duration, 0, n)
	for i := range n {
		if i%40 == 39 {
			k.Clock.Advance(time.Second) // stay under 50 commands per second (ws-protocol §3.3)
		}
		cmd := []string{"turn_on", "turn_off"}[i%2]
		start := time.Now()
		ws.send(fmt.Sprintf(`{"id":%d,"type":"command","entity":%q,"command":%q}`, i+1, light, cmd))
		k.Next(sets, 5*time.Second)
		samples = append(samples, time.Since(start))
		if m := ws.until(result(float64(i + 1))); m["ok"] != true {
			t.Fatalf("command %d: %v", i, m)
		}
	}
	report(t, "G-05", samples, 250*time.Millisecond)
}

// TestLatencyAutomation is the G-06 proxy: a device report published on
// the broker until the automation's action has been dispatched (arch §8.4).
func TestLatencyAutomation(t *testing.T) {
	const (
		a  = "0xa4c1380000000001"
		b  = "0xa4c1380000000002"
		sa = "switch." + a + "_switch"
		sb = "switch." + b + "_switch"
	)
	k := testkit.StartScenario(t, "scenarios/rig-like.json")
	k.Ready(7)
	k.WaitState(sa, "off")
	rules, errs, err := automation.Parse([]byte(`[{"version":1,"name":"A to B",
	 "triggers":[{"type":"state","entity":"` + sa + `"}],
	 "actions":[{"type":"command","entity":"` + sb + `","command":"toggle"}]}]`))
	if err != nil || len(errs) > 0 {
		t.Fatal(err, errs)
	}
	traces := make(chan automation.Trace, 1)
	eng := automation.New(automation.Options{Service: k.Service, Clock: k.Clock, Rules: rules,
		OnTrace: func(tr automation.Trace) { traces <- tr }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = eng.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	n := benchN()
	samples := make([]time.Duration, 0, n)
	state := "OFF"
	for i := 0; len(samples) < n; i++ {
		k.Clock.Advance(time.Second) // stay clear of loop protection (rule-format §6.3)
		state = map[string]string{"OFF": "ON", "ON": "OFF"}[state]
		start := time.Now()
		if err := k.Sim.Report(a, map[string]any{"state": state}); err != nil {
			t.Fatal(err)
		}
		select {
		case tr := <-traces:
			if tr.Result != automation.ResultCompleted {
				t.Fatalf("trace = %+v", tr)
			}
			samples = append(samples, time.Since(start))
		case <-time.After(time.Second):
			if i > 10 && len(samples) == 0 {
				t.Fatal("the automation never ran")
			}
			// The engine may not have subscribed yet; report again.
		}
	}
	report(t, "G-06", samples, 100*time.Millisecond)
}
