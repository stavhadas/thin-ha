package service

import (
	"context"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/registry"
	"github.com/stavhadas/thin-ha/internal/state"
)

func ptr[T any](v T) *T { return &v }

func TestEdits(t *testing.T) {
	r := start(t)
	r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == swR })
	ctx := context.Background()
	user := WithRole(ctx, RoleUser)

	// Only admins edit.
	if _, err := r.svc.CreateArea(user, "Kitchen"); CodeOf(err) != CodeForbidden {
		t.Fatalf("user create = %v", err)
	}
	if _, err := r.svc.UpdateEntity(user, swR, registry.EntityPatch{Favorite: ptr(true)}); CodeOf(err) != CodeForbidden {
		t.Fatalf("user update = %v", err)
	}
	for _, f := range []func() error{
		func() error { _, err := r.svc.RenameArea(user, "area_x", "x"); return err },
		func() error { return r.svc.SetAreaOrder(user, nil) },
		func() error { return r.svc.DeleteArea(user, "area_x") },
		func() error { _, err := r.svc.UpdateDevice(user, sw, registry.DevicePatch{}); return err },
	} {
		if CodeOf(f()) != CodeForbidden {
			t.Fatal("a user edit was allowed")
		}
	}

	if _, err := r.svc.CreateArea(ctx, "   "); CodeOf(err) != CodeValidation {
		t.Fatalf("blank name = %v", err)
	}
	k, err := r.svc.CreateArea(ctx, "Kitchen")
	if err != nil || len(k.ID) != 31 {
		t.Fatalf("create = %+v, %v", k, err)
	}
	if a, ok := r.svc.Area(k.ID); !ok || a.Name != "Kitchen" {
		t.Fatalf("area = %+v", a)
	}
	if _, err := r.svc.RenameArea(ctx, "area_x", "x"); CodeOf(err) != CodeNotFound {
		t.Fatalf("rename unknown = %v", err)
	}
	if _, err := r.svc.RenameArea(ctx, k.ID, "Cuisine"); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.SetAreaOrder(ctx, []string{"area_x"}); CodeOf(err) != CodeValidation {
		t.Fatalf("bad order = %v", err)
	}
	if err := r.svc.SetAreaOrder(ctx, []string{k.ID}); err != nil {
		t.Fatal(err)
	}

	// A subscriber sees entity_updated for metadata changes.
	_, sub := r.svc.SubscribeStates(50, EntityFilter{}, nil, []string{"switch"})
	defer sub.Close()

	if _, err := r.svc.UpdateDevice(ctx, sw, registry.DevicePatch{AreaID: ptr("area_x")}); CodeOf(err) != CodeValidation {
		t.Fatalf("unknown area = %v", err)
	}
	if _, err := r.svc.UpdateDevice(ctx, sw, registry.DevicePatch{Name: ptr("")}); CodeOf(err) != CodeValidation {
		t.Fatalf("blank device name = %v", err)
	}
	if _, err := r.svc.UpdateDevice(ctx, "0xnope", registry.DevicePatch{}); CodeOf(err) != CodeNotFound {
		t.Fatalf("unknown device = %v", err)
	}
	d, err := r.svc.UpdateDevice(ctx, sw, registry.DevicePatch{Name: ptr("Hall"), AreaID: ptr(k.ID)})
	if err != nil || d.Name != "Hall" || d.AreaID != k.ID {
		t.Fatalf("device = %+v, %v", d, err)
	}
	r.until(t, EventDeviceUpdated, nil)
	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case ev := <-sub.C():
			if ev.Type == EventEntityUpdated {
				e := ev.Data.(Entity)
				if e.AreaID != k.ID || e.Name[:4] != "Hall" {
					t.Fatalf("updated entity = %+v", e)
				}
				seen[ev.EntityID] = true
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("entity_updated seen for %v", seen)
		}
	}

	if _, err := r.svc.UpdateEntity(ctx, "switch.nope", registry.EntityPatch{}); CodeOf(err) != CodeEntityNotFound {
		t.Fatalf("unknown entity = %v", err)
	}
	if _, err := r.svc.UpdateEntity(ctx, swR, registry.EntityPatch{Name: ptr("")}); CodeOf(err) != CodeValidation {
		t.Fatalf("blank entity name = %v", err)
	}
	long := string(make([]byte, 65))
	if _, err := r.svc.UpdateEntity(ctx, swR, registry.EntityPatch{Icon: &long}); CodeOf(err) != CodeValidation {
		t.Fatalf("long icon = %v", err)
	}
	if _, err := r.svc.UpdateEntity(ctx, swR, registry.EntityPatch{AreaID: ptr("area_x")}); CodeOf(err) != CodeValidation {
		t.Fatalf("unknown area = %v", err)
	}
	e, err := r.svc.UpdateEntity(ctx, swR, registry.EntityPatch{Name: ptr(" Porch "), Favorite: ptr(true)})
	if err != nil || e.Name != "Porch" || !e.Favorite {
		t.Fatalf("entity = %+v, %v", e, err)
	}

	// Deleting the area announces the device and its entities again.
	if err := r.svc.DeleteArea(ctx, "area_x"); CodeOf(err) != CodeNotFound {
		t.Fatalf("delete unknown = %v", err)
	}
	if err := r.svc.DeleteArea(ctx, k.ID); err != nil {
		t.Fatal(err)
	}
	ev := r.until(t, EventDeviceUpdated, func(ev state.Event) bool { return ev.Data.(Device).AreaID == "" })
	if ev.Data.(Device).ID != sw {
		t.Fatalf("device event = %+v", ev)
	}

	// entity_removed passes a domain filter by the ID's domain.
	r.svc.states.Publish(state.Event{Type: EventEntityRemoved, EntityID: swL, Data: map[string]any{"entity_id": swL}})
	r.svc.states.Publish(state.Event{Type: EventEntityRemoved, EntityID: cont, Data: map[string]any{"entity_id": cont}})
	for {
		select {
		case ev := <-sub.C():
			if ev.Type == EventEntityRemoved {
				if ev.EntityID != swL {
					t.Fatalf("removed = %+v", ev)
				}
				return
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no entity_removed")
		}
	}
}
