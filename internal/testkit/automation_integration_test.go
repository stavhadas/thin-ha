//go:build integration

package testkit_test

import (
	"context"
	"testing"

	"github.com/stavhadas/thin-ha/internal/automation"
	"github.com/stavhadas/thin-ha/internal/testkit"
)

// TestAutomationAToB is the M1 exit rule against the simulated rig: switch
// A turning on turns switch B on, through the adapter and the simulator.
func TestAutomationAToB(t *testing.T) {
	const (
		a  = "0xa4c1380000000001"
		b  = "0xa4c1380000000002"
		sa = "switch." + a + "_switch"
		sb = "switch." + b + "_switch"
	)
	k := testkit.StartScenario(t, "scenarios/rig-like.json")
	k.Ready(7)
	rules, errs, err := automation.Parse([]byte(`[{"version":1,"name":"A to B",
	 "triggers":[{"type":"state","entity":"` + sa + `","from":"off","to":"on"}],
	 "actions":[{"type":"command","entity":"` + sb + `","command":"turn_on"}]}]`))
	if err != nil || len(errs) > 0 {
		t.Fatal(err, errs)
	}
	traces := make(chan automation.Trace, 10)
	eng := automation.New(automation.Options{Service: k.Service, Clock: k.Clock, Rules: rules,
		OnTrace: func(tr automation.Trace) { traces <- tr }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = eng.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	k.WaitState(sa, "off")
	k.WaitState(sb, "off")
	k.Eventually("engine subscribed", func() bool {
		// Run's subscription is in place once a report reaches it; re-report
		// until the rule has fired.
		if err := k.Sim.Report(a, map[string]any{"state": "OFF"}); err != nil {
			t.Fatal(err)
		}
		if err := k.Sim.Report(a, map[string]any{"state": "ON"}); err != nil {
			t.Fatal(err)
		}
		select {
		case tr := <-traces:
			if tr.Result != automation.ResultCompleted {
				t.Fatalf("trace = %+v", tr)
			}
			return true
		default:
			return false
		}
	})
	k.WaitState(sb, "on")
}
