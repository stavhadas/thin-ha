package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/state"
)

func errCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func (r *rig) state(t *testing.T, id string) state.State {
	t.Helper()
	st, ok := r.svc.states.Get(id)
	if !ok {
		t.Fatalf("%s has no state", id)
	}
	return st
}

// restarted returns a second service over the rig's registry and database,
// with the helpers loaded, as after a restart.
func (r *rig) restarted(t *testing.T) *Service {
	t.Helper()
	again := New(Options{Registry: r.svc.reg, States: state.New(r.clk, state.NewBus()), Adapter: r.ad, Clock: r.clk, DB: r.svc.db})
	if err := again.LoadHelpers(context.Background()); err != nil {
		t.Fatal(err)
	}
	return again
}

func TestToggleHelper(t *testing.T) {
	r := start(t)
	ctx := WithSystem(context.Background())
	if _, err := r.svc.CreateHelper(ctx, json.RawMessage(`{"version":1,"type":"toggle","name":"Guests","slug":"guests","extra":1}`)); errCode(err) != CodeValidation {
		t.Fatalf("invalid = %v", err)
	}
	h, err := r.svc.CreateHelper(ctx, json.RawMessage(`{"version":1,"type":"toggle","name":"Guests","slug":"guests"}`))
	if err != nil || h.EntityID != "toggle.guests" {
		t.Fatalf("create = %+v, %v", h, err)
	}
	added := r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == "toggle.guests" })
	if e := added.Data.(Entity); e.Name != "Guests" || !e.Available || e.State != "off" {
		t.Fatalf("added = %+v", e)
	}
	if _, err := r.svc.CreateHelper(ctx, json.RawMessage(`{"version":1,"type":"toggle","name":"Again","slug":"guests"}`)); errCode(err) != CodeSlugTaken {
		t.Fatalf("taken = %v", err)
	}
	if _, err := r.svc.Command(ctx, "toggle.guests", "toggle", nil); err != nil {
		t.Fatal(err)
	}
	if st := r.state(t, "toggle.guests"); st.State != "on" {
		t.Fatalf("state = %v", st.State)
	}
	r.until(t, EventCommand, func(ev state.Event) bool { return ev.EntityID == "toggle.guests" })
	if _, err := r.svc.Command(ctx, "toggle.guests", "start", nil); errCode(err) != CodeValidation {
		t.Fatalf("timer command on a toggle = %v", err)
	}
	if r.ad.cmds != nil {
		t.Fatalf("a helper command reached the adapter: %v", r.ad.cmds)
	}

	// Restart: the last state comes back; with initial it is fixed.
	again := r.restarted(t)
	if st, _ := again.states.Get("toggle.guests"); st.State != "on" || !st.Available {
		t.Fatalf("restored = %+v", st)
	}
	if _, err := r.svc.UpdateHelper(ctx, "toggle.guests", HelperPatch{Name: ptr("Visitors"), Initial: ptr("off")}); err != nil {
		t.Fatal(err)
	}
	if e, _ := r.svc.Entity("toggle.guests"); e.Name != "Visitors" {
		t.Fatalf("renamed = %q", e.Name)
	}
	if _, err := r.svc.UpdateHelper(ctx, "toggle.guests", HelperPatch{Restore: ptr(true)}); errCode(err) != CodeValidation {
		t.Fatalf("timer setting on a toggle = %v", err)
	}
	if _, err := r.svc.UpdateHelper(ctx, "toggle.guests", HelperPatch{Initial: ptr("maybe")}); errCode(err) != CodeValidation {
		t.Fatalf("bad initial = %v", err)
	}
	if _, err := r.svc.UpdateHelper(ctx, "toggle.nope", HelperPatch{}); errCode(err) != CodeNotFound {
		t.Fatalf("update unknown = %v", err)
	}
	if st, _ := r.restarted(t).states.Get("toggle.guests"); st.State != "off" {
		t.Fatalf("initial off = %v", st.State)
	}
	if hs := r.svc.Helpers(); len(hs) != 1 || hs[0].Doc.Name != "Visitors" {
		t.Fatalf("helpers = %+v", hs)
	}

	if err := r.svc.DeleteHelper(ctx, "toggle.guests"); err != nil {
		t.Fatal(err)
	}
	r.until(t, EventEntityRemoved, func(ev state.Event) bool { return ev.EntityID == "toggle.guests" })
	if _, ok := r.svc.Entity("toggle.guests"); ok {
		t.Fatal("entity survived")
	}
	if _, err := r.svc.Command(ctx, "toggle.guests", "toggle", nil); errCode(err) != CodeEntityNotFound {
		t.Fatalf("command after delete = %v", err)
	}
	if err := r.svc.DeleteHelper(ctx, "toggle.guests"); errCode(err) != CodeNotFound {
		t.Fatalf("delete twice = %v", err)
	}
}

func TestTimerHelper(t *testing.T) {
	r := start(t)
	ctx := WithSystem(context.Background())
	const id = "timer.tea"
	if _, err := r.svc.CreateHelper(ctx, json.RawMessage(`{"version":1,"type":"timer","name":"Tea","slug":"tea","default_duration":"3m","restore":true}`)); err != nil {
		t.Fatal(err)
	}
	if st := r.state(t, id); st.State != TimerIdle {
		t.Fatalf("new = %v", st.State)
	}
	if _, err := r.svc.Command(ctx, id, "start", nil); err != nil {
		t.Fatal(err)
	}
	st := r.state(t, id)
	if st.State != TimerActive || st.Attributes["duration"] != "3m" || st.Attributes["remaining"] != "3m" ||
		st.Attributes["finishes_at"] != "2027-04-02T19:03:00.000Z" {
		t.Fatalf("started = %+v", st)
	}
	r.clk.Advance(time.Minute)
	if _, err := r.svc.Command(ctx, id, "pause", nil); err != nil {
		t.Fatal(err)
	}
	if st := r.state(t, id); st.State != TimerPaused || st.Attributes["remaining"] != "2m" || st.Attributes["finishes_at"] != nil {
		t.Fatalf("paused = %+v", st)
	}
	r.clk.Advance(10 * time.Minute) // paused: nothing fires
	if _, err := r.svc.Command(ctx, id, "pause", nil); err != nil {
		t.Fatal(err) // pausing a paused timer does nothing
	}
	if _, err := r.svc.Command(ctx, id, "start", nil); err != nil {
		t.Fatal(err) // resumes with 2m left
	}
	if st := r.state(t, id); st.State != TimerActive || st.Attributes["remaining"] != "2m" {
		t.Fatalf("resumed = %+v", st)
	}
	r.clk.Advance(2 * time.Minute)
	r.until(t, EventHelper, func(ev state.Event) bool {
		return ev.EntityID == id && ev.Data.(map[string]any)["event_type"] == TimerFinished
	})
	if st := r.state(t, id); st.State != TimerIdle || st.Attributes["duration"] != "3m" || st.Attributes["remaining"] != nil {
		t.Fatalf("finished = %+v", st)
	}

	// cancel fires cancelled; cancelling an idle timer does nothing.
	if _, err := r.svc.Command(ctx, id, "start", map[string]any{"duration": "10s"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Command(ctx, id, "cancel", nil); err != nil {
		t.Fatal(err)
	}
	r.until(t, EventHelper, func(ev state.Event) bool { return ev.Data.(map[string]any)["event_type"] == TimerCancelled })
	if _, err := r.svc.Command(ctx, id, "cancel", nil); err != nil {
		t.Fatal(err)
	}
	r.clk.Advance(time.Minute)
	if st := r.state(t, id); st.State != TimerIdle || st.Attributes["duration"] != "10s" {
		t.Fatalf("cancelled = %+v", st)
	}

	// Restart while active: it finishes at the same time (restore).
	if _, err := r.svc.Command(ctx, id, "start", map[string]any{"duration": "5m"}); err != nil {
		t.Fatal(err)
	}
	r.clk.Advance(time.Minute)
	again := r.restarted(t)
	if st, _ := again.states.Get(id); st.State != TimerActive || st.Attributes["remaining"] != "4m" {
		t.Fatalf("restored = %+v", st)
	}
	_ = r.svc.DeleteHelper(ctx, id) // the first service stops its timer
	r.clk.Advance(4 * time.Minute)
	if st, _ := again.states.Get(id); st.State != TimerIdle {
		t.Fatalf("restored timer didn't finish: %+v", st)
	}
}

func TestTimerRestoreRules(t *testing.T) {
	ctx := WithSystem(context.Background())
	r2 := start(t)
	for _, doc := range []string{
		`{"version":1,"type":"timer","name":"Kept","slug":"kept","default_duration":"10m","restore":true}`,
		`{"version":1,"type":"timer","name":"Reset","slug":"reset","default_duration":"10m","restore":false}`,
		`{"version":1,"type":"timer","name":"Paused","slug":"paused","default_duration":"10m","restore":true}`,
		`{"version":1,"type":"timer","name":"Late","slug":"late","default_duration":"1m","restore":true}`,
	} {
		if _, err := r2.svc.CreateHelper(ctx, json.RawMessage(doc)); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"timer.kept", "timer.reset", "timer.paused", "timer.late"} {
		if _, err := r2.svc.Command(ctx, id, "start", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r2.svc.Command(ctx, "timer.paused", "pause", nil); err != nil {
		t.Fatal(err)
	}
	// Simulate downtime: stop the running service's timers without firing,
	// then jump 7 minutes, past late's end by 6 (beyond the 5-minute grace).
	r2.svc.helpers.mu.Lock()
	for _, h := range r2.svc.helpers.all {
		r2.svc.stopTimer(h)
	}
	r2.svc.helpers.mu.Unlock()
	r2.clk.Jump(7 * time.Minute)
	again := r2.restarted(t)
	want := map[string]any{"timer.kept": TimerActive, "timer.reset": TimerIdle, "timer.paused": TimerPaused, "timer.late": TimerIdle}
	for id, s := range want {
		if st, _ := again.states.Get(id); st.State != s {
			t.Errorf("%s = %v, want %v", id, st.State, s)
		}
	}
	if st, _ := again.states.Get("timer.kept"); st.Attributes["remaining"] != "3m" {
		t.Errorf("kept remaining = %v", st.Attributes["remaining"])
	}
	if st, _ := again.states.Get("timer.paused"); st.Attributes["remaining"] != "10m" {
		t.Errorf("paused remaining = %v", st.Attributes["remaining"])
	}
	if got := FormatDuration(90*time.Minute + 5*time.Second); got != "1h30m5s" {
		t.Errorf("format = %q", got)
	}
	if got := FormatDuration(0); got != "0s" {
		t.Errorf("format 0 = %q", got)
	}
}
