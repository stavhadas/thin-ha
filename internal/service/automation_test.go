package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/state"
)

type fakeRunner struct{ running map[string]bool }

func (f *fakeRunner) Start(id string, _ bool) (string, error) {
	if f.running[id] {
		return "", &Error{Code: CodeAlreadyRunning, Detail: "running"}
	}
	return "01J00000000000000000000000", nil
}
func (f *fakeRunner) Running(id string) bool { return f.running[id] }

func TestAutomations(t *testing.T) {
	r := start(t)
	ctx := WithSystem(context.Background())
	r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == light })
	doc := func(entity, extra string) json.RawMessage {
		return json.RawMessage(`{"version":1,"name":"Evening","triggers":[{"type":"state","entity":"` + entity + `","to":"on"}],
			"actions":[{"type":"command","entity":"` + light + `","command":"turn_on"}` + extra + `]}`)
	}

	problems, err := r.svc.ValidateAutomation(ctx, doc("switch.nope", ""))
	if err != nil || len(problems) != 1 || problems[0].Code != CodeEntityNotFound || problems[0].Path != "/triggers/0/entity" {
		t.Fatalf("validate = %+v, %v", problems, err)
	}
	if _, err := r.svc.CreateAutomation(ctx, doc("switch.nope", "")); errCode(err) != CodeValidation {
		t.Fatalf("invalid = %v", err)
	}
	if _, err := r.svc.RunAutomation(ctx, "aut_nope", false); errCode(err) != CodeNotFound {
		t.Fatalf("run unknown = %v", err)
	}

	sc, err := r.svc.CreateScene(ctx, json.RawMessage(`{"version":1,"name":"S","targets":[{"entity":"`+light+`","command":"turn_off"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	a, err := r.svc.CreateAutomation(ctx, doc(swL, `,{"type":"scene","scene":"`+sc.ID+`"}`))
	if err != nil || !strings.HasPrefix(a.ID, "aut_") || !a.Doc.Enabled || a.Running || !a.LastRunAt.IsZero() {
		t.Fatalf("create = %+v, %v", a, err)
	}
	ev := r.until(t, EventAutomationChanged, nil)
	if ev.Data.(map[string]any)["automation_id"] != a.ID {
		t.Fatalf("event = %+v", ev)
	}
	if _, err := r.svc.RunAutomation(ctx, a.ID, false); errCode(err) != CodeInternal {
		t.Fatalf("run without an engine = %v", err)
	}
	runner := &fakeRunner{running: map[string]bool{a.ID: true}}
	r.svc.SetAutomationRunner(runner)
	if got, _ := r.svc.Automation(a.ID); !got.Running {
		t.Fatal("not running")
	}
	if _, err := r.svc.RunAutomation(ctx, a.ID, false); errCode(err) != CodeAlreadyRunning {
		t.Fatalf("already running = %v", err)
	}
	runner.running[a.ID] = false
	if id, err := r.svc.RunAutomation(ctx, a.ID, true); err != nil || id == "" {
		t.Fatalf("run = %q, %v", id, err)
	}

	// A run's trace: one write, a finished event, and the record's last run.
	r.svc.RunStarted(a.ID, "01J00000000000000000000000")
	if ev := r.until(t, EventAutomationRun, nil); ev.Data.(map[string]any)["phase"] != "started" {
		t.Fatalf("started = %+v", ev)
	}
	trace := json.RawMessage(`{"automation_id":"` + a.ID + `","run_id":"01J00000000000000000000000","started_at":"2027-04-02T19:00:00.000Z","result":"completed"}`)
	r.svc.RunFinished(ctx, a.ID, "01J00000000000000000000000", trace)
	if ev := r.until(t, EventAutomationRun, nil); ev.Data.(map[string]any)["result"] != "completed" {
		t.Fatalf("finished = %+v", ev)
	}
	if got, ok := r.svc.AutomationTrace(a.ID); !ok || string(got) != string(trace) {
		t.Fatalf("trace = %s", got)
	}
	if got, _ := r.svc.Automation(a.ID); got.LastResult != "completed" || !got.LastRunAt.Equal(time.Date(2027, 4, 2, 19, 0, 0, 0, time.UTC)) {
		t.Fatalf("record = %+v", got)
	}
	r.svc.RunFinished(ctx, "aut_gone", "x", trace) // deleted meanwhile: ignored

	// Replace, disable.
	r.clk.Advance(time.Second)
	b, err := r.svc.ReplaceAutomation(ctx, a.ID, doc(swR, ""))
	if err != nil || b.Doc.Triggers[0].Entity != swR || !b.Created.Equal(a.Created) || !b.Updated.After(a.Updated) {
		t.Fatalf("replace = %+v, %v", b, err)
	}
	if _, err := r.svc.ReplaceAutomation(ctx, "aut_nope", doc(swR, "")); errCode(err) != CodeNotFound {
		t.Fatalf("replace unknown = %v", err)
	}
	off, err := r.svc.SetAutomationEnabled(ctx, a.ID, false)
	if err != nil || off.Doc.Enabled || !strings.Contains(string(off.Raw), `"enabled":false`) {
		t.Fatalf("disable = %+v, %v", off, err)
	}
	if _, err := r.svc.SetAutomationEnabled(ctx, "aut_nope", true); errCode(err) != CodeNotFound {
		t.Fatalf("enable unknown = %v", err)
	}

	// Broken references (§6.5): a deleted scene and a removed device.
	c, err := r.svc.CreateAutomation(ctx, doc(swL, `,{"type":"scene","scene":"`+sc.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeleteScene(ctx, sc.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.RemoveDevice(ctx, sw, true); err != nil {
		t.Fatal(err)
	}
	got, _ := r.svc.Automation(c.ID)
	if len(got.Problems) != 2 || got.Problems[0].Path != "/actions/1/scene" || got.Problems[1].Path != "/triggers/0/entity" {
		t.Fatalf("problems = %+v", got.Problems)
	}

	// The automations survive a restart.
	again := New(Options{Registry: r.svc.reg, States: r.svc.states, Adapter: r.ad, Clock: r.clk, DB: r.svc.db})
	if err := again.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if all := again.Automations(); len(all) != 2 || all[0].LastResult == "" && all[1].LastResult == "" {
		t.Fatalf("reloaded = %+v", all)
	}

	if err := r.svc.DeleteAutomation(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeleteAutomation(ctx, a.ID); errCode(err) != CodeNotFound {
		t.Fatalf("delete twice = %v", err)
	}
	if _, ok := r.svc.AutomationTrace(a.ID); ok {
		t.Fatal("trace survived")
	}

	// The M1 file import: valid documents are saved, the rest skipped.
	// A missing entity is kept as a problem.
	n := r.svc.ImportAutomations(ctx, []json.RawMessage{doc(light, ""), doc("switch.gone", ""), json.RawMessage(`{"version":1}`)})
	if n != 2 || len(r.svc.Automations()) != 3 {
		t.Fatalf("imported %d, have %d", n, len(r.svc.Automations()))
	}
	if bare := New(Options{Registry: r.svc.reg, States: r.svc.states, Adapter: r.ad, Clock: r.clk}); bare.ImportAutomations(ctx, []json.RawMessage{doc(light, "")}) != 0 {
		t.Fatal("imported without a database")
	}
}

func TestNotifications(t *testing.T) {
	r := start(t)
	ctx := WithSource(WithSystem(context.Background()), Source{Kind: "automation", ID: "aut_1"})
	long := strings.Repeat("é", 150)
	n, err := r.svc.Notify(ctx, "  "+long+"  ", "hello")
	if err != nil || len([]rune(n.Title)) != 100 || !strings.HasSuffix(n.Title, "…") || n.Source.ID != "aut_1" {
		t.Fatalf("notify = %+v, %v", n, err)
	}
	if ev := r.until(t, EventNotification, nil); ev.Data.(Notification).ID != n.ID {
		t.Fatalf("event = %+v", ev)
	}
	for i := range KeepNotifications + 5 {
		r.clk.Advance(time.Millisecond)
		if _, err := r.svc.Notify(context.Background(), "n", strings.Repeat("x", i%3)); err != nil {
			t.Fatal(err)
		}
	}
	page, err := r.svc.Notifications(context.Background(), false, 0, "")
	if err != nil || len(page.Items) != 50 || page.Unread != KeepNotifications || page.NextCursor != page.Items[49].ID {
		t.Fatalf("page = %d items, unread %d, next %q, %v", len(page.Items), page.Unread, page.NextCursor, err)
	}
	if page.Items[0].Source.Kind != "user" {
		t.Fatalf("source = %+v", page.Items[0].Source)
	}
	id := page.Items[0].ID
	if got, err := r.svc.SetNotificationRead(ctx, id, true); err != nil || !got.Read {
		t.Fatalf("read = %+v, %v", got, err)
	}
	if got, err := r.svc.SetNotificationRead(ctx, id, true); err != nil || !got.Read {
		t.Fatalf("read again = %+v, %v", got, err)
	}
	if _, err := r.svc.SetNotificationRead(ctx, "ntf_nope", true); errCode(err) != CodeNotFound {
		t.Fatalf("read unknown = %v", err)
	}
	if err := r.svc.MarkAllNotificationsRead(ctx); err != nil {
		t.Fatal(err)
	}
	if p, _ := r.svc.Notifications(ctx, true, 10, ""); p.Unread != 0 || len(p.Items) != 0 {
		t.Fatalf("unread = %+v", p)
	}
	if err := r.svc.DeleteNotification(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeleteNotification(ctx, id); errCode(err) != CodeNotFound {
		t.Fatalf("delete twice = %v", err)
	}

	// Without a database every call fails cleanly.
	bare := New(Options{Registry: r.svc.reg, States: r.svc.states, Adapter: r.ad, Clock: r.clk})
	for _, err := range []error{
		func() error { _, err := bare.Notify(ctx, "x", ""); return err }(),
		func() error { _, err := bare.Notifications(ctx, false, 1, ""); return err }(),
		func() error { _, err := bare.SetNotificationRead(ctx, "x", true); return err }(),
		bare.MarkAllNotificationsRead(ctx),
		bare.DeleteNotification(ctx, "x"),
		func() error { _, err := bare.CreateAutomation(ctx, json.RawMessage(`{}`)); return err }(),
		func() error { _, err := bare.CreateHelper(ctx, json.RawMessage(`{}`)); return err }(),
		func() error { _, err := bare.CreateScene(ctx, json.RawMessage(`{}`)); return err }(),
	} {
		if errCode(err) != CodeInternal {
			t.Errorf("without a database = %v", err)
		}
	}
	if err := bare.Load(ctx); err != nil {
		t.Fatal(err)
	}
}
