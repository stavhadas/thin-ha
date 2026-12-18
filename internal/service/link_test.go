package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/state"
)

const (
	btn    = "0x70c59cfffe3e5311"
	action = "event." + btn + "_action"
)

// withButton adds a TS0044-like button to the rig's devices.
func withButton(t *testing.T, r *rig) {
	t.Helper()
	r.ad.set(func(f *fakeAdapter) {
		f.devices = append(f.devices, adapter.Device{ID: btn, Manufacturer: "Tuya", Model: "TS0044", PowerSource: adapter.PowerBattery,
			Interview: adapter.InterviewSuccessful, Supported: true,
			Capabilities: []adapter.Capability{{Key: "action", Domain: "event", Label: "Button",
				Attributes: map[string]any{"event_types": []string{"1_single", "1_double"}}}}})
	})
	r.send(adapter.Event{Kind: adapter.EventDevices})
	r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == action })
}

func fieldCodes(err error) []string {
	var e *Error
	if !errors.As(err, &e) {
		return nil
	}
	var out []string
	for _, f := range e.Fields {
		out = append(out, f.Path+" "+f.Code)
	}
	return out
}

func TestLinkValidation(t *testing.T) {
	r := start(t)
	withButton(t, r)
	ctx := WithSystem(context.Background())
	for name, tc := range map[string]struct {
		doc  LinkDoc
		want []string
	}{
		"version":      {LinkDoc{Version: 2, Name: "x", Entities: []string{swL, swR}}, []string{"/version const"}},
		"name":         {LinkDoc{Version: 1, Name: "  ", Entities: []string{swL, swR}}, []string{"/name length"}},
		"no entities":  {LinkDoc{Version: 1, Name: "x"}, []string{"/entities min_items"}},
		"one member":   {LinkDoc{Version: 1, Name: "x", Entities: []string{swL}}, []string{"/entities min_members"}},
		"twice":        {LinkDoc{Version: 1, Name: "x", Entities: []string{swL, swL}}, []string{"/entities/1 unique"}},
		"missing":      {LinkDoc{Version: 1, Name: "x", Entities: []string{swL, "switch.0x0000000000000000_x"}}, []string{"/entities/1 entity_not_found"}},
		"sensor":       {LinkDoc{Version: 1, Name: "x", Entities: []string{swL, cont}}, []string{"/entities/1 domain"}},
		"not a button": {LinkDoc{Version: 1, Name: "x", Entities: []string{swL}, Buttons: []LinkButton{{Entity: swR, EventType: "1_single"}}}, []string{"/buttons/0/entity domain"}},
		"bad press":    {LinkDoc{Version: 1, Name: "x", Entities: []string{swL}, Buttons: []LinkButton{{Entity: action, EventType: "4_hold"}}}, []string{"/buttons/0/event_type unknown_event_type"}},
		"press twice": {LinkDoc{Version: 1, Name: "x", Entities: []string{swL}, Buttons: []LinkButton{
			{Entity: action, EventType: "1_single"}, {Entity: action, EventType: "1_single"}}}, []string{"/buttons/1 unique"}},
	} {
		_, err := r.svc.CreateLink(ctx, tc.doc)
		if CodeOf(err) != CodeValidation || !slices.Equal(fieldCodes(err), tc.want) {
			t.Errorf("%s: %v %v", name, err, fieldCodes(err))
		}
	}
	if _, err := r.svc.CreateLink(WithPrincipal(ctx, Principal{Role: RoleUser}), LinkDoc{Version: 1, Name: "x", Entities: []string{swL, swR}}); CodeOf(err) != CodeForbidden {
		t.Fatalf("user = %v", err)
	}
	if len(r.svc.Links()) != 0 {
		t.Fatal("a refused link was saved")
	}
}

func TestLinkCRUD(t *testing.T) {
	r := start(t)
	withButton(t, r)
	ctx := WithSystem(context.Background())

	l, err := r.svc.CreateLink(ctx, LinkDoc{Version: 1, Name: " Hall ", Entities: []string{swL, light}})
	if err != nil {
		t.Fatal(err)
	}
	if l.Doc.Name != "Hall" || len(l.ID) != 30 || l.ID[:4] != "lnk_" || !l.Created.Equal(epoch) || l.Paused || len(l.Problems) != 0 {
		t.Fatalf("created = %+v", l)
	}
	if ev := r.until(t, EventLinkAdded, nil); ev.Data.(Link).ID != l.ID {
		t.Fatalf("event = %+v", ev)
	}

	// An entity is in at most one link; the link itself may keep it.
	if _, err := r.svc.CreateLink(ctx, LinkDoc{Version: 1, Name: "x", Entities: []string{swR, light}}); !slices.Equal(fieldCodes(err), []string{"/entities/1 already_linked"}) {
		t.Fatalf("second link = %v", err)
	}
	r.clk.Advance(1000)
	l2, err := r.svc.ReplaceLink(ctx, l.ID, LinkDoc{Version: 1, Name: "Hall", Entities: []string{swL, light},
		Buttons: []LinkButton{{Entity: action, EventType: "1_double"}}})
	if err != nil || !l2.Created.Equal(l.Created) || !l2.Updated.After(l.Updated) || len(l2.Doc.Buttons) != 1 {
		t.Fatalf("replaced = %+v, %v", l2, err)
	}
	r.until(t, EventLinkUpdated, nil)
	if _, err := r.svc.ReplaceLink(ctx, "lnk_01J0000000000000000000000Z", l2.Doc); CodeOf(err) != CodeNotFound {
		t.Fatalf("replace unknown = %v", err)
	}

	// Paused by loop protection until saved again.
	r.svc.PauseLink(l.ID)
	r.svc.PauseLink(l.ID) // once
	if ev := r.until(t, EventLinkUpdated, nil); !ev.Data.(Link).Paused {
		t.Fatalf("pause event = %+v", ev)
	}
	if got, _ := r.svc.Link(l.ID); !got.Paused {
		t.Fatal("not paused")
	}
	if got, _ := r.svc.ReplaceLink(ctx, l.ID, l2.Doc); got.Paused {
		t.Fatal("saving didn't resume")
	}

	// A link survives a restart (LoadLinks), and a removed member becomes a problem.
	db := r.svc.db
	again := New(Options{Registry: r.svc.reg, States: r.svc.states, Adapter: r.ad, Clock: r.clk, DB: db})
	if err := again.LoadLinks(ctx); err != nil {
		t.Fatal(err)
	}
	if got := again.Links(); len(got) != 1 || got[0].Doc.Name != "Hall" || got[0].Paused {
		t.Fatalf("reloaded = %+v", got)
	}
	if err := r.svc.RemoveDevice(ctx, btn, false); err != nil {
		t.Fatal(err)
	}
	ev := r.until(t, EventLinkUpdated, func(ev state.Event) bool { return len(ev.Data.(Link).Problems) > 0 })
	if p := ev.Data.(Link).Problems; len(p) != 1 || p[0] != (Problem{Code: CodeEntityNotFound, Path: "/buttons/0/entity"}) {
		t.Fatalf("problems = %+v", p)
	}

	if err := r.svc.DeleteLink(WithPrincipal(ctx, Principal{Role: RoleUser}), l.ID); CodeOf(err) != CodeForbidden {
		t.Fatalf("user delete = %v", err)
	}
	if err := r.svc.DeleteLink(ctx, l.ID); err != nil {
		t.Fatal(err)
	}
	if ev := r.until(t, EventLinkRemoved, nil); ev.Data.(map[string]any)["link_id"] != l.ID {
		t.Fatalf("removed event = %+v", ev)
	}
	if err := r.svc.DeleteLink(ctx, l.ID); CodeOf(err) != CodeNotFound {
		t.Fatalf("delete twice = %v", err)
	}
	if _, ok := r.svc.Link(l.ID); ok {
		t.Fatal("still there")
	}
}

func TestLinksWithoutStore(t *testing.T) {
	r := start(t)
	r.svc.db = nil
	ctx := WithSystem(context.Background())
	if _, err := r.svc.CreateLink(ctx, LinkDoc{Version: 1, Name: "x", Entities: []string{swL, swR}}); CodeOf(err) != CodeInternal {
		t.Fatalf("create = %v", err)
	}
	if err := r.svc.DeleteLink(ctx, "lnk_x"); CodeOf(err) != CodeInternal {
		t.Fatalf("delete = %v", err)
	}
	if err := r.svc.LoadLinks(ctx); err != nil {
		t.Fatal(err)
	}
}
