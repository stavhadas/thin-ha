package registry

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func TestEdits(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "r.db")
	r, err := Open(ctx, openDB(t, path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Sync(ctx, "zigbee", []DeviceSpec{switchSpec()}); err != nil {
		t.Fatal(err)
	}
	kitchen, err := r.CreateArea(ctx, "area_k", "Kitchen")
	if err != nil || kitchen.Order != 0 {
		t.Fatalf("create = %+v, %v", kitchen, err)
	}
	if _, err := r.CreateArea(ctx, "area_h", "Hall"); err != nil {
		t.Fatal(err)
	}
	if a, err := r.RenameArea(ctx, "area_h", "Hallway"); err != nil || a.Name != "Hallway" {
		t.Fatalf("rename = %+v, %v", a, err)
	}
	if _, err := r.RenameArea(ctx, "area_x", "X"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rename unknown = %v", err)
	}
	for _, bad := range [][]string{{"area_h"}, {"area_h", "area_h"}, {"area_h", "area_x"}} {
		if err := r.SetAreaOrder(ctx, bad); !errors.Is(err, ErrInvalidOrder) {
			t.Fatalf("order %v = %v", bad, err)
		}
	}
	if err := r.SetAreaOrder(ctx, []string{"area_h", "area_k"}); err != nil {
		t.Fatal(err)
	}
	if a := r.Areas(); a[0].ID != "area_h" || a[1].Order != 1 {
		t.Fatalf("areas = %+v", a)
	}
	if a, ok := r.Area("area_k"); !ok || a.Order != 1 {
		t.Fatalf("area = %+v", a)
	}

	// Device: rename and area; its entities follow.
	left := EntityID("switch", ieee, "switch_left")
	right := EntityID("switch", ieee, "switch_right")
	if _, _, err := r.UpdateDevice(ctx, ieee, DevicePatch{AreaID: ptr("area_x")}); !errors.Is(err, ErrUnknownArea) {
		t.Fatalf("unknown area = %v", err)
	}
	if _, _, err := r.UpdateDevice(ctx, "0xnope", DevicePatch{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown device = %v", err)
	}
	// The right entity gets a name of its own first; only the left follows.
	if _, err := r.UpdateEntity(ctx, right, EntityPatch{Name: ptr("Porch")}); err != nil {
		t.Fatal(err)
	}
	d, renamed, err := r.UpdateDevice(ctx, ieee, DevicePatch{Name: ptr("Hall switch"), AreaID: ptr("area_k")})
	if err != nil || d.Name != "Hall switch" || d.AreaID != "area_k" || !slices.Equal(renamed, []string{left}) {
		t.Fatalf("device = %+v, %v, %v", d, renamed, err)
	}
	if e, _ := r.Entity(left); e.Name != "Hall switch Left" {
		t.Fatalf("left name = %q", e.Name)
	}
	if e, _ := r.Entity(left); e.AreaID != "area_k" {
		t.Fatalf("entity area = %q", e.AreaID)
	}

	// Entity: its own area, name, icon and flags; the ID stays.
	e, err := r.UpdateEntity(ctx, right, EntityPatch{Name: ptr("Porch"), AreaID: ptr("area_h"), Icon: ptr("mdi:porch"),
		Hidden: ptr(true), Favorite: ptr(true)})
	if err != nil || e.ID != right || e.Name != "Porch" || e.AreaID != "area_h" || !e.Hidden || !e.Favorite || e.Icon != "mdi:porch" {
		t.Fatalf("entity = %+v, %v", e, err)
	}
	if _, err := r.UpdateEntity(ctx, right, EntityPatch{AreaID: ptr("area_x")}); !errors.Is(err, ErrUnknownArea) {
		t.Fatalf("unknown area = %v", err)
	}
	if _, err := r.UpdateEntity(ctx, "switch.nope", EntityPatch{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown entity = %v", err)
	}

	// A Sync keeps the user's edits.
	if _, err := r.Sync(ctx, "zigbee", []DeviceSpec{switchSpec()}); err != nil {
		t.Fatal(err)
	}
	// Everything survives a reopen.
	r2, err := Open(ctx, openDB(t, path))
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := r2.Device(ieee); d.Name != "Hall switch" {
		t.Fatalf("reopened device = %+v", d)
	}
	if e, _ := r2.Entity(right); e.Name != "Porch" || !e.Favorite || e.AreaID != "area_h" {
		t.Fatalf("reopened entity = %+v", e)
	}

	// Deleting an area unassigns the device and the entity that used it.
	if err := r.DeleteArea(ctx, "area_h"); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteArea(ctx, "area_h"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice = %v", err)
	}
	if e, _ := r.Entity(right); e.AreaID != "area_k" { // follows the device again
		t.Fatalf("entity area after delete = %q", e.AreaID)
	}
	if err := r.DeleteArea(ctx, "area_k"); err != nil {
		t.Fatal(err)
	}
	if d, _ := r.Device(ieee); d.AreaID != "" {
		t.Fatalf("device area after delete = %q", d.AreaID)
	}

	// Removing a device deletes it and its entities.
	gone, err := r.RemoveDevice(ctx, ieee)
	if err != nil || len(gone) != 2 || gone[0] != left {
		t.Fatalf("remove = %v, %v", gone, err)
	}
	if _, err := r.RemoveDevice(ctx, ieee); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove twice = %v", err)
	}
	if len(r.Devices())+len(r.Entities()) != 0 {
		t.Fatal("device still listed")
	}
	// Pairing it again creates it as new.
	ch, err := r.Sync(ctx, "zigbee", []DeviceSpec{switchSpec()})
	if err != nil || len(ch.Added) != 1 {
		t.Fatalf("re-pair = %v, %v", ch, err)
	}
}

func TestLocalEntities(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "r.db")
	r, err := Open(ctx, openDB(t, path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Sync(ctx, "zigbee", []DeviceSpec{switchSpec()}); err != nil {
		t.Fatal(err)
	}
	if err := r.AddLocalEntity(ctx, Entity{ID: "switch." + ieee + "_switch_left", Domain: "toggle"}); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("taken = %v", err)
	}
	if err := r.AddLocalEntity(ctx, Entity{ID: "toggle.guests", Domain: "toggle", Property: "guests", Name: "Guests"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.UpdateEntity(ctx, "toggle.guests", EntityPatch{Favorite: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	// Renaming keeps the user's settings.
	if err := r.AddLocalEntity(ctx, Entity{ID: "toggle.guests", Domain: "toggle", Property: "guests", Name: "Visitors"}); err != nil {
		t.Fatal(err)
	}
	r2, err := Open(ctx, openDB(t, path))
	if err != nil {
		t.Fatal(err)
	}
	e, ok := r2.Entity("toggle.guests")
	if !ok || e.Name != "Visitors" || !e.Favorite || e.DeviceID != "" || string(e.Capabilities) != "{}" {
		t.Fatalf("reloaded = %+v", e)
	}
	if ids := r2.EntityIDs(""); !slices.Equal(ids, []string{"toggle.guests"}) {
		t.Fatalf("local ids = %v", ids)
	}
	if err := r2.RemoveLocalEntity(ctx, "switch."+ieee+"_switch_left"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove device entity = %v", err)
	}
	if err := r2.RemoveLocalEntity(ctx, "toggle.guests"); err != nil {
		t.Fatal(err)
	}
	if err := r2.RemoveLocalEntity(ctx, "toggle.guests"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove twice = %v", err)
	}
	r3, err := Open(ctx, openDB(t, path))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r3.Entity("toggle.guests"); ok {
		t.Fatal("entity survived its removal")
	}
}
