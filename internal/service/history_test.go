package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/store"
)

type fakeHistory struct {
	states, before []store.HistoryState
	events         []store.HistoryEvent
	lastQ          store.HistoryQuery
	lastL          store.LogbookQuery
	err            error
}

func (f *fakeHistory) HistoryStates(_ context.Context, q store.HistoryQuery) ([]store.HistoryState, error) {
	f.lastQ = q
	return f.states, f.err
}

func (f *fakeHistory) HistoryBefore(context.Context, []string, time.Time, time.Time) ([]store.HistoryState, error) {
	return f.before, f.err
}

func (f *fakeHistory) Logbook(_ context.Context, q store.LogbookQuery) ([]store.HistoryEvent, error) {
	f.lastL = q
	return f.events, f.err
}

func TestHistoryQuery(t *testing.T) {
	r := start(t)
	ctx := WithSystem(context.Background())
	if _, _, err := r.svc.History(ctx, HistoryQuery{}); CodeOf(err) != CodeInternal {
		t.Fatalf("no reader: %v", err)
	}
	if _, _, err := r.svc.Logbook(ctx, LogbookQuery{}); CodeOf(err) != CodeInternal {
		t.Fatalf("no reader: %v", err)
	}
	f := &fakeHistory{
		before: []store.HistoryState{{EntityID: "sensor.a", At: epoch.Add(-time.Hour), State: json.RawMessage(`20`)}},
		states: []store.HistoryState{
			{Seq: 7, EntityID: "sensor.a", At: epoch, State: json.RawMessage(`21`), Attrs: json.RawMessage(`{"x":1}`)},
			{Seq: 8, EntityID: "sensor.other", At: epoch, State: json.RawMessage(`1`)},
		},
	}
	r.svc.history = f
	flushes := 0
	r.svc.flushH = func(context.Context) { flushes++ }
	defer func() {
		if flushes == 0 {
			t.Error("queries didn't flush the recorder")
		}
	}()
	from := epoch.Add(-time.Minute)
	series, next, err := r.svc.History(ctx, HistoryQuery{EntityIDs: []string{"sensor.a", "sensor.b", "sensor.a"}, From: from, Limit: 2})
	if err != nil || len(series) != 2 || len(series[0].Points) != 2 || len(series[1].Points) != 0 || next == "" {
		t.Fatalf("history = %+v, %q, %v", series, next, err)
	}
	if p := series[0].Points; !p[0].At.Equal(from) || p[0].State != 20.0 || p[1].Attributes["x"] != 1.0 {
		t.Fatalf("points = %+v", p)
	}
	if !f.lastQ.To.After(epoch) {
		t.Fatalf("to = %v", f.lastQ.To)
	}
	if _, _, err := r.svc.History(ctx, HistoryQuery{EntityIDs: []string{"sensor.a"}, From: from, Limit: 2, Cursor: next}); err != nil ||
		f.lastQ.AfterTS != epoch.UnixMilli() || f.lastQ.AfterSeq != 8 {
		t.Fatalf("cursor: %+v, %v", f.lastQ, err)
	}
	for _, c := range []string{"!!", encodeCursor("l", 1), encodeCursor("h", 1), encodeCursor("h", -1, 2), "aDp4OjE"} {
		if _, _, err := r.svc.History(ctx, HistoryQuery{EntityIDs: []string{"sensor.a"}, From: from, Limit: 2, Cursor: c}); CodeOf(err) != CodeValidation {
			t.Errorf("cursor %q: %v", c, err)
		}
	}
	if _, _, err := r.svc.History(ctx, HistoryQuery{EntityIDs: []string{"sensor.a"}, From: epoch, To: epoch}); CodeOf(err) != CodeValidation {
		t.Fatalf("empty range: %v", err)
	}
	f.err = errors.New("db down")
	if _, _, err := r.svc.History(ctx, HistoryQuery{EntityIDs: []string{"sensor.a"}, From: from, Limit: 2}); CodeOf(err) != CodeInternal {
		t.Fatalf("store error: %v", err)
	}
	if _, _, err := r.svc.History(ctx, HistoryQuery{EntityIDs: []string{"sensor.a"}, From: from, Limit: 2, Cursor: next}); CodeOf(err) != CodeInternal {
		t.Fatalf("store error: %v", err)
	}
}

func TestLogbookMessages(t *testing.T) {
	r := start(t)
	ctx := WithSystem(context.Background())
	ev := func(kind, entity, device, data string) store.HistoryEvent {
		return store.HistoryEvent{ID: 9, At: epoch, Kind: kind, EntityID: entity, DeviceID: device, Data: json.RawMessage(data)}
	}
	f := &fakeHistory{events: []store.HistoryEvent{
		ev("state_changed", "switch.x", "0x1", `{"state":"on"}`),
		ev("state_changed", "cover.x", "0x1", `{"state":"opening"}`),
		ev("availability", "switch.x", "0x1", `{"available":true}`),
		ev("availability", "switch.x", "0x1", `{"available":false}`),
		ev("event", "event.x", "0x1", `{"event_type":"1_single"}`),
		ev("event", "event.x", "0x1", `{}`),
		ev("command", "switch.x", "0x1", `{"command":"toggle","source":{"kind":"automation","id":"Night"}}`),
		ev("command", "switch.x", "0x1", `{"command":"toggle","source":{"kind":"user"}}`),
		ev("device_joined", "", "0x1", `{}`),
		ev("device_interviewed", "", "0x1", `{"result":"successful","supported":true}`),
		ev("device_interviewed", "", "0x1", `{"result":"failed"}`),
		ev("device_left", "", "0x1", `{}`),
		ev("device_removed", "", "0x1", `{}`),
		ev("other", "", "", `{}`),
	}}
	r.svc.history = f
	want := []string{"switch.x turned on", "cover.x changed to opening", "switch.x is available again", "switch.x became unavailable",
		"event.x: 1_single", "event.x was pressed", "toggle sent to switch.x by automation Night", "toggle sent to switch.x",
		"0x1 joined the network", "0x1 was set up", "0x1 could not be set up", "0x1 left the network", "0x1 was removed", "other"}
	entries, next, err := r.svc.Logbook(ctx, LogbookQuery{Limit: len(want), AreaID: "area_none"})
	if err != nil || len(entries) != len(want) || next == "" || !f.lastL.Area {
		t.Fatalf("logbook = %d, %q, %v", len(entries), next, err)
	}
	for i, e := range entries {
		if e.Message != want[i] {
			t.Errorf("%d: %q, want %q", i, e.Message, want[i])
		}
	}
	if _, _, err := r.svc.Logbook(ctx, LogbookQuery{Limit: 1, Cursor: next}); err != nil || f.lastL.BeforeID != 9 {
		t.Fatalf("cursor: %+v, %v", f.lastL, err)
	}
	if _, _, err := r.svc.Logbook(ctx, LogbookQuery{Limit: 1, Cursor: "x"}); CodeOf(err) != CodeValidation {
		t.Fatalf("bad cursor: %v", err)
	}
	if _, _, err := r.svc.Logbook(ctx, LogbookQuery{Limit: 1, From: epoch, To: epoch}); CodeOf(err) != CodeValidation {
		t.Fatalf("empty range: %v", err)
	}
	f.err = errors.New("db down")
	if _, _, err := r.svc.Logbook(ctx, LogbookQuery{Limit: 1}); CodeOf(err) != CodeInternal {
		t.Fatalf("store error: %v", err)
	}
}

func TestSource(t *testing.T) {
	if src := SourceOf(context.Background()); src.Kind != "user" {
		t.Fatalf("default = %+v", src)
	}
	ctx := WithSource(context.Background(), Source{Kind: "automation", ID: "Night"})
	if src := SourceOf(ctx); src.ID != "Night" {
		t.Fatalf("source = %+v", src)
	}
}
