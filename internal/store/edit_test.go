package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestEdits(t *testing.T) {
	ctx := context.Background()
	db := open(t, filepath.Join(t.TempDir(), "e.db"), nil)
	for i, id := range []string{"area_a", "area_b"} {
		if err := db.InsertArea(ctx, AreaRow{ID: id, Name: id, Sort: i}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.InsertArea(ctx, AreaRow{ID: "area_a", Name: "dup"}); err == nil {
		t.Fatal("duplicate area accepted")
	}
	if err := db.RenameArea(ctx, "area_a", "Kitchen"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAreaOrder(ctx, []string{"area_b", "area_a"}); err != nil {
		t.Fatal(err)
	}
	areas, _ := db.Areas(ctx)
	if len(areas) != 2 || areas[0].ID != "area_b" || areas[1].Name != "Kitchen" || areas[1].Sort != 1 {
		t.Fatalf("areas = %+v", areas)
	}

	d := DeviceRow{ID: "0x01", Adapter: "zigbee", Name: "Dev", PowerSource: "mains", Status: "ready"}
	e := EntityRow{ID: "switch.0x01_switch", DeviceID: "0x01", Domain: "switch", Property: "state", Name: "Dev"}
	if err := db.SaveDevice(ctx, d, []EntityRow{e}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateDevice(ctx, "0x01", "Lamp", "area_a"); err != nil {
		t.Fatal(err)
	}
	e.Name, e.AreaID, e.Icon, e.Hidden, e.Favorite = "Lamp switch", "area_b", "mdi:lamp", true, true
	if err := db.UpdateEntity(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateDevice(ctx, "0x01", "Lamp", "area_nope"); err == nil {
		t.Fatal("unknown area accepted")
	}
	devs, _ := db.Devices(ctx)
	ents, _ := db.Entities(ctx)
	if devs[0].Name != "Lamp" || devs[0].AreaID != "area_a" {
		t.Fatalf("device = %+v", devs[0])
	}
	if g := ents[0]; g.Name != "Lamp switch" || g.AreaID != "area_b" || g.Icon != "mdi:lamp" || !g.Hidden || !g.Favorite {
		t.Fatalf("entity = %+v", g)
	}

	// Deleting an area unassigns what was in it.
	if err := db.DeleteArea(ctx, "area_a"); err != nil {
		t.Fatal(err)
	}
	if devs, _ := db.Devices(ctx); devs[0].AreaID != "" {
		t.Fatalf("device area after delete = %q", devs[0].AreaID)
	}

	if err := db.DeleteDevice(ctx, "0x01"); err != nil {
		t.Fatal(err)
	}
	devs, _ = db.Devices(ctx)
	ents, _ = db.Entities(ctx)
	if len(devs)+len(ents) != 0 {
		t.Fatalf("after delete: %v %v", devs, ents)
	}
}
