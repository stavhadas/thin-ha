package store

import (
	"context"
	"encoding/json"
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
	latest, err := db.LatestHistoryStates(ctx)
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
	if _, err := db.LatestHistoryStates(ctx); err == nil {
		t.Fatal("closed db read")
	}
	if _, err := db.PurgeHistory(ctx, at(3), 2); err == nil {
		t.Fatal("closed db purge")
	}
}
