package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestRegistryRows(t *testing.T) {
	ctx := context.Background()
	db := open(t, filepath.Join(t.TempDir(), "r.db"), nil)
	if _, err := db.sql.ExecContext(ctx, `INSERT INTO areas (id, name, sort) VALUES ('area_b', 'B', 1), ('area_a', 'A', 0)`); err != nil {
		t.Fatal(err)
	}
	areas, err := db.Areas(ctx)
	if err != nil || len(areas) != 2 || areas[0].ID != "area_a" {
		t.Fatalf("areas = %v, %v", areas, err)
	}

	d := DeviceRow{ID: "0x01", Adapter: "zigbee", Name: "Dev", PowerSource: "mains", Status: "interviewing"}
	e := EntityRow{ID: "switch.0x01_switch", DeviceID: "0x01", Domain: "switch", Property: "state", Name: "Dev"}
	if err := db.SaveDevice(ctx, d, []EntityRow{e}); err != nil {
		t.Fatal(err)
	}

	// An update keeps user fields and changes adapter fields.
	d.Name, d.Model, d.Status, d.AreaID = "Ignored", "TS0011", "ready", "area_a"
	e.Name, e.DeviceClass, e.Capabilities, e.Favorite = "Ignored", "outlet", json.RawMessage(`{"a":1}`), true
	if err := db.SaveDevice(ctx, d, []EntityRow{e}); err != nil {
		t.Fatal(err)
	}
	devs, err := db.Devices(ctx)
	if err != nil || len(devs) != 1 {
		t.Fatalf("devices = %v, %v", devs, err)
	}
	if g := devs[0]; g.Name != "Dev" || g.Model != "TS0011" || g.Status != "ready" || g.AreaID != "" {
		t.Fatalf("device = %+v", g)
	}
	ents, err := db.Entities(ctx)
	if err != nil || len(ents) != 1 {
		t.Fatalf("entities = %v, %v", ents, err)
	}
	if g := ents[0]; g.Name != "Dev" || g.DeviceClass != "outlet" || string(g.Capabilities) != `{"a":1}` || g.Favorite {
		t.Fatalf("entity = %+v", g)
	}

	if err := db.SetDeviceStatus(ctx, "0x01", "removed"); err != nil {
		t.Fatal(err)
	}
	if devs, _ := db.Devices(ctx); devs[0].Status != "removed" {
		t.Fatalf("status = %q", devs[0].Status)
	}

	// A bad status breaks the CHECK constraint and nothing is written.
	if err := db.SetDeviceStatus(ctx, "0x01", "bogus"); err == nil {
		t.Fatal("bogus status accepted")
	}
	if err := db.SaveDevice(ctx, DeviceRow{ID: "0x02", Adapter: "z", Name: "x", PowerSource: "solar", Status: "ready"}, nil); err == nil {
		t.Fatal("bad power source accepted")
	}
}
