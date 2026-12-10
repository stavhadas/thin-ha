package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestDocs(t *testing.T) {
	ctx := context.Background()
	db := open(t, filepath.Join(t.TempDir(), "d.db"), nil)
	t0 := time.UnixMilli(1_000).UTC()
	t1 := time.UnixMilli(2_000).UTC()
	a := DocRow{ID: "aut_1", Doc: json.RawMessage(`{"name":"A"}`), Version: 1, Created: t0, Updated: t0}
	if err := db.PutDoc(ctx, Automations, a); err != nil {
		t.Fatal(err)
	}
	a.Doc, a.Updated, a.Created = json.RawMessage(`{"name":"B"}`), t1, t1 // Created is kept
	if err := db.PutDoc(ctx, Automations, a); err != nil {
		t.Fatal(err)
	}
	if err := db.PutDoc(ctx, Scenes, DocRow{ID: "scn_1", Doc: json.RawMessage(`{}`), Version: 1, Created: t0, Updated: t0}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutDoc(ctx, Automations, DocRow{ID: "aut_bad", Doc: json.RawMessage(`{`)}); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	got, err := db.Docs(ctx, Automations)
	if err != nil || len(got) != 1 || string(got[0].Doc) != `{"name":"B"}` || !got[0].Created.Equal(t0) || !got[0].Updated.Equal(t1) {
		t.Fatalf("automations = %+v, %v", got, err)
	}
	if err := db.PutDoc(ctx, Links, DocRow{ID: "lnk_1", Doc: json.RawMessage(`{"name":"L"}`), Version: 1, Created: t0, Updated: t0}); err != nil {
		t.Fatal(err)
	}
	if l, err := db.Docs(ctx, Links); err != nil || len(l) != 1 || l[0].ID != "lnk_1" {
		t.Fatalf("links = %+v, %v", l, err)
	}
	if err := db.DeleteDoc(ctx, Links, "lnk_1"); err != nil {
		t.Fatal(err)
	}
	if n, err := db.CountDocs(ctx, Scenes); err != nil || n != 1 {
		t.Fatalf("scenes = %d, %v", n, err)
	}

	// A trace goes with its automation.
	if err := db.PutTrace(ctx, "aut_1", json.RawMessage(`{"result":"completed"}`)); err != nil {
		t.Fatal(err)
	}
	if err := db.PutTrace(ctx, "aut_1", json.RawMessage(`{"result":"conditions_failed"}`)); err != nil {
		t.Fatal(err)
	}
	if err := db.PutTrace(ctx, "aut_nope", json.RawMessage(`{}`)); err == nil {
		t.Fatal("trace of an unknown automation accepted")
	}
	tr, err := db.Traces(ctx)
	if err != nil || string(tr["aut_1"]) != `{"result":"conditions_failed"}` {
		t.Fatalf("traces = %v, %v", tr, err)
	}
	if err := db.DeleteDoc(ctx, Automations, "aut_1"); err != nil {
		t.Fatal(err)
	}
	if tr, _ := db.Traces(ctx); len(tr) != 0 {
		t.Fatalf("trace kept after delete: %v", tr)
	}
	if n, _ := db.CountDocs(ctx, Automations); n != 0 {
		t.Fatalf("automations = %d", n)
	}
}

func TestHelpersAndTimers(t *testing.T) {
	ctx := context.Background()
	db := open(t, filepath.Join(t.TempDir(), "h.db"), nil)
	now := time.UnixMilli(5_000).UTC()
	h := HelperRow{EntityID: "timer.laundry", Config: json.RawMessage(`{"type":"timer"}`), Created: now, Updated: now}
	if err := db.PutHelper(ctx, h); err != nil {
		t.Fatal(err)
	}
	if err := db.SetHelperState(ctx, "timer.laundry", json.RawMessage(`"active"`)); err != nil {
		t.Fatal(err)
	}
	h.Config = json.RawMessage(`{"type":"timer","name":"L"}`)
	if err := db.PutHelper(ctx, h); err != nil { // keeps the state
		t.Fatal(err)
	}
	hs, err := db.Helpers(ctx)
	if err != nil || len(hs) != 1 || string(hs[0].State) != `"active"` || string(hs[0].Config) != `{"type":"timer","name":"L"}` {
		t.Fatalf("helpers = %+v, %v", hs, err)
	}

	for i, r := range []TimerRow{
		{ID: "t2", Kind: "timer", Owner: "timer.laundry", FireAt: now.Add(2 * time.Second)},
		{ID: "t1", Kind: "delay", Owner: "aut_1", FireAt: now.Add(time.Second), Payload: json.RawMessage(`{"path":"actions/1"}`)},
		{ID: "t3", Kind: "for", Owner: "aut_1", FireAt: now.Add(3 * time.Second)},
	} {
		if err := db.PutTimer(ctx, r); err != nil {
			t.Fatal(i, err)
		}
	}
	ts, err := db.PendingTimers(ctx)
	if err != nil || len(ts) != 3 || ts[0].ID != "t1" || string(ts[0].Payload) != `{"path":"actions/1"}` || string(ts[1].Payload) != `{}` {
		t.Fatalf("timers = %+v, %v", ts, err)
	}
	if err := db.DeleteTimer(ctx, "t3"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteTimersOf(ctx, "aut_1"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteHelper(ctx, "timer.laundry"); err != nil {
		t.Fatal(err)
	}
	ts, _ = db.PendingTimers(ctx)
	hs, _ = db.Helpers(ctx)
	if len(ts) != 0 || len(hs) != 0 {
		t.Fatalf("left: timers %+v, helpers %+v", ts, hs)
	}
}

func TestNotifications(t *testing.T) {
	ctx := context.Background()
	db := open(t, filepath.Join(t.TempDir(), "n.db"), nil)
	base := time.UnixMilli(10_000).UTC()
	for i, id := range []string{"ntf_A", "ntf_B", "ntf_C"} {
		n := NotificationRow{ID: id, At: base.Add(time.Duration(i) * time.Hour), Title: id, SourceKind: "automation", SourceID: "aut_1"}
		if err := db.InsertNotification(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	list, unread, err := db.Notifications(ctx, NotificationQuery{Limit: 2})
	if err != nil || unread != 3 || len(list) != 2 || list[0].ID != "ntf_C" || list[1].ID != "ntf_B" || list[0].SourceID != "aut_1" {
		t.Fatalf("page 1 = %+v, %d, %v", list, unread, err)
	}
	list, _, _ = db.Notifications(ctx, NotificationQuery{Before: "ntf_B", Limit: 2})
	if len(list) != 1 || list[0].ID != "ntf_A" {
		t.Fatalf("page 2 = %+v", list)
	}
	if err := db.SetNotificationRead(ctx, "ntf_A", true); err != nil {
		t.Fatal(err)
	}
	list, unread, _ = db.Notifications(ctx, NotificationQuery{UnreadOnly: true, Limit: 10})
	if unread != 2 || len(list) != 2 {
		t.Fatalf("unread = %+v, %d", list, unread)
	}
	if n, ok, err := db.Notification(ctx, "ntf_A"); err != nil || !ok || !n.Read || !n.At.Equal(base) {
		t.Fatalf("ntf_A = %+v, %v, %v", n, ok, err)
	}
	if _, ok, err := db.Notification(ctx, "ntf_X"); err != nil || ok {
		t.Fatalf("ntf_X found: %v, %v", ok, err)
	}

	// Purging keeps the newest ones.
	if err := db.PurgeNotifications(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkAllNotificationsRead(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteNotification(ctx, "ntf_C"); err != nil {
		t.Fatal(err)
	}
	list, unread, _ = db.Notifications(ctx, NotificationQuery{Limit: 10})
	if unread != 0 || len(list) != 1 || list[0].ID != "ntf_B" {
		t.Fatalf("after purge = %+v, %d", list, unread)
	}
}
