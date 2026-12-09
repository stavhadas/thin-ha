package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	ctx := context.Background()
	db := open(t, filepath.Join(t.TempDir(), "h.db"), nil)
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }

	if err := db.AppendHistory(ctx, nil, nil); err != nil {
		t.Fatal(err)
	}
	states := []HistoryState{
		{EntityID: "sensor.a", At: at(0), State: json.RawMessage(`20.5`)},
		{EntityID: "light.b", At: at(1), State: json.RawMessage(`"on"`), Attrs: json.RawMessage(`{"brightness":120}`)},
		{EntityID: "sensor.a", At: at(2), State: json.RawMessage(`21`)},
		{EntityID: "sensor.a", At: at(2), State: json.RawMessage(`21.5`)}, // same ts: the later row wins
		{EntityID: "light.b", At: at(3), State: json.RawMessage(`"unavailable"`)},
	}
	events := []HistoryEvent{
		{At: at(1), Kind: "state_changed", EntityID: "light.b", DeviceID: "0x01", Data: json.RawMessage(`{"state":"on"}`)},
		{At: at(4), Kind: "device_joined", DeviceID: "0x02"},
	}
	if err := db.AppendHistory(ctx, states, events); err != nil {
		t.Fatal(err)
	}
	if only, err := db.LatestHistoryStates(ctx, time.Minute); err != nil || len(only) != 2 || string(only[0].State) != `"unavailable"` {
		t.Fatalf("window = %+v, %v", only, err) // light.b at 3 and sensor.a at 2 are within a minute of 3
	}
	if only, err := db.LatestHistoryStates(ctx, 0); err != nil || len(only) != 1 {
		t.Fatalf("window 0 = %+v, %v", only, err)
	}
	latest, err := db.LatestHistoryStates(ctx, time.Hour)
	if err != nil || len(latest) != 2 {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	if latest[0].EntityID != "light.b" || string(latest[0].State) != `"unavailable"` || latest[0].Attrs != nil ||
		latest[1].EntityID != "sensor.a" || string(latest[1].State) != `21.5` || !latest[1].At.Equal(at(2)) {
		t.Fatalf("latest = %+v", latest)
	}

	// Invalid JSON is refused and the whole batch rolls back.
	if err := db.AppendHistory(ctx, []HistoryState{{EntityID: "x", At: at(9), State: json.RawMessage(`{`)}}, nil); err == nil {
		t.Fatal("invalid state accepted")
	}
	if err := db.AppendHistory(ctx, nil, []HistoryEvent{{At: at(9), Kind: "k", Data: json.RawMessage(`{`)}}); err == nil {
		t.Fatal("invalid data accepted")
	}

	// Purge in batches of 2: rows before minute 3.
	n, err := db.PurgeHistory(ctx, at(3), 2)
	if err != nil || n != 2 {
		t.Fatalf("purge 1 = %d, %v", n, err)
	}
	n, err = db.PurgeHistory(ctx, at(3), 2)
	if err != nil || n != 2 {
		t.Fatalf("purge 2 = %d, %v", n, err)
	}
	if n, _ = db.PurgeHistory(ctx, at(3), 2); n != 0 {
		t.Fatalf("purge 3 = %d", n)
	}
	var left, logLeft int
	_ = db.sql.QueryRowContext(ctx, `SELECT count(*) FROM history_states`).Scan(&left)
	_ = db.sql.QueryRowContext(ctx, `SELECT count(*) FROM history_events`).Scan(&logLeft)
	if left != 1 || logLeft != 1 {
		t.Fatalf("left = %d states, %d events", left, logLeft)
	}

	_ = db.Close()
	if _, err := db.LatestHistoryStates(ctx, time.Hour); err == nil {
		t.Fatal("closed db read")
	}
	if _, err := db.PurgeHistory(ctx, at(3), 2); err == nil {
		t.Fatal("closed db purge")
	}
}

func TestHistoryQueries(t *testing.T) {
	ctx := context.Background()
	db := open(t, filepath.Join(t.TempDir(), "q.db"), nil)
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	var states []HistoryState
	for m := range 6 {
		states = append(states, HistoryState{EntityID: "sensor.a", At: at(m), State: json.RawMessage(`1`)},
			HistoryState{EntityID: "sensor.b", At: at(m), State: json.RawMessage(`2`)})
	}
	events := []HistoryEvent{
		{At: at(0), Kind: "device_joined", DeviceID: "0x01"},
		{At: at(1), Kind: "state_changed", EntityID: "switch.a", DeviceID: "0x01"},
		{At: at(2), Kind: "state_changed", EntityID: "switch.b", DeviceID: "0x02"},
		{At: at(3), Kind: "device_joined", DeviceID: "0x02"},
		{At: at(4), Kind: "command", EntityID: "switch.a", DeviceID: "0x01", Data: json.RawMessage(`{"command":"toggle"}`)},
	}
	if err := db.AppendHistory(ctx, states, events); err != nil {
		t.Fatal(err)
	}

	// Pages of 3 over minutes [1, 4): 6 rows, oldest first, both entities.
	q := HistoryQuery{EntityIDs: []string{"sensor.a", "sensor.b"}, From: at(1), To: at(4), Limit: 3}
	p1, err := db.HistoryStates(ctx, q)
	if err != nil || len(p1) != 3 || p1[0].EntityID != "sensor.a" || !p1[0].At.Equal(at(1)) || p1[1].EntityID != "sensor.b" {
		t.Fatalf("page 1 = %+v, %v", p1, err)
	}
	q.AfterTS, q.AfterSeq = p1[2].At.UnixMilli(), p1[2].Seq
	p2, err := db.HistoryStates(ctx, q)
	if err != nil || len(p2) != 3 || !p2[2].At.Equal(at(3)) || p2[0].Seq <= p1[2].Seq {
		t.Fatalf("page 2 = %+v, %v", p2, err)
	}
	q.AfterTS, q.AfterSeq = p2[2].At.UnixMilli(), p2[2].Seq
	if p3, err := db.HistoryStates(ctx, q); err != nil || len(p3) != 0 {
		t.Fatalf("page 3 = %+v, %v", p3, err)
	}
	if none, err := db.HistoryBefore(ctx, []string{"sensor.b"}, at(1), at(1)); err != nil || len(none) != 0 {
		t.Fatalf("empty window = %+v, %v", none, err)
	}
	before, err := db.HistoryBefore(ctx, []string{"sensor.b", "sensor.none"}, at(1), at(-60))
	if err != nil || len(before) != 1 || before[0].EntityID != "sensor.b" || !before[0].At.Equal(at(0)) {
		t.Fatalf("before = %+v, %v", before, err)
	}

	kinds := func(evs []HistoryEvent) (out []string) {
		for _, e := range evs {
			out = append(out, e.Kind+":"+e.EntityID+e.DeviceID)
		}
		return out
	}
	for _, c := range []struct {
		q    LogbookQuery
		want string
	}{
		{LogbookQuery{Limit: 10}, "[command:switch.a0x01 device_joined:0x02 state_changed:switch.b0x02 state_changed:switch.a0x01 device_joined:0x01]"},
		{LogbookQuery{Limit: 2}, "[command:switch.a0x01 device_joined:0x02]"},
		{LogbookQuery{Limit: 2, BeforeID: 4}, "[state_changed:switch.b0x02 state_changed:switch.a0x01]"},
		{LogbookQuery{Limit: 10, From: at(1), To: at(3)}, "[state_changed:switch.b0x02 state_changed:switch.a0x01]"},
		{LogbookQuery{Limit: 10, EntityID: "switch.a"}, "[command:switch.a0x01 state_changed:switch.a0x01]"},
		{LogbookQuery{Limit: 10, DeviceID: "0x02"}, "[device_joined:0x02 state_changed:switch.b0x02]"},
		{LogbookQuery{Limit: 10, Area: true, AreaEntityIDs: []string{"switch.b"}, AreaDeviceIDs: []string{"0x01"}},
			"[state_changed:switch.b0x02 device_joined:0x01]"},
		{LogbookQuery{Limit: 10, Area: true}, "[]"},
	} {
		got, err := db.Logbook(ctx, c.q)
		if err != nil || fmt.Sprint(kinds(got)) != c.want {
			t.Errorf("%+v = %v, %v; want %s", c.q, kinds(got), err, c.want)
		}
	}
	if got, _ := db.Logbook(ctx, LogbookQuery{Limit: 1}); string(got[0].Data) != `{"command":"toggle"}` || !got[0].At.Equal(at(4)) {
		t.Fatalf("entry = %+v", got[0])
	}

	_ = db.Close()
	if _, err := db.HistoryStates(ctx, q); err == nil {
		t.Fatal("closed db")
	}
	if _, err := db.Logbook(ctx, LogbookQuery{Limit: 1}); err == nil {
		t.Fatal("closed db")
	}
}
