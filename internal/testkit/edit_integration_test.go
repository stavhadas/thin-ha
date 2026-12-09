//go:build integration

package testkit_test

import (
	"net/http"
	"testing"

	"github.com/stavhadas/thin-ha/internal/testkit"
)

type area struct {
	ID, Name string
	Order    int
}

func TestEditAreasDevicesEntities(t *testing.T) {
	k := testkit.Start(t)
	k.Ready(1)

	// Areas: create, rename with If-Match, reorder, delete.
	var kitchen, hall area
	if code := k.JSON(http.MethodPost, "/api/v1/areas", `{"name":" Kitchen "}`, &kitchen); code != http.StatusCreated || kitchen.Name != "Kitchen" {
		t.Fatalf("create = %d %+v", code, kitchen)
	}
	code, _, h := k.DoWith(http.MethodPost, "/api/v1/areas", `{"name":"Hall"}`, nil)
	if code != http.StatusCreated || h.Get("ETag") == "" {
		t.Fatalf("create hall = %d %v", code, h)
	}
	var list struct{ Areas []area }
	k.JSON(http.MethodGet, "/api/v1/areas", "", &list)
	hall = list.Areas[1]
	etag := h.Get("ETag")
	if code, _, _ := k.DoWith(http.MethodPatch, "/api/v1/areas/"+hall.ID, `{"name":"Hallway"}`, map[string]string{"If-Match": etag}); code != http.StatusOK {
		t.Fatalf("rename = %d", code)
	}
	if code, _, _ := k.DoWith(http.MethodPatch, "/api/v1/areas/"+hall.ID, `{"name":"Stale"}`, map[string]string{"If-Match": etag}); code != http.StatusPreconditionFailed {
		t.Fatalf("stale rename = %d", code)
	}
	if code, _ := k.Do(http.MethodPut, "/api/v1/areas/order", `{"area_ids":["`+hall.ID+`","`+kitchen.ID+`"]}`); code != http.StatusNoContent {
		t.Fatalf("order = %d", code)
	}
	k.JSON(http.MethodGet, "/api/v1/areas", "", &list)
	if list.Areas[0].Name != "Hallway" || list.Areas[1].Order != 1 {
		t.Fatalf("areas = %+v", list.Areas)
	}

	// Device: rename and move; its entity follows.
	var dev struct {
		Name   string
		AreaID *string `json:"area_id"`
	}
	if code := k.JSON(http.MethodPatch, "/api/v1/devices/"+bulb, `{"name":"Desk lamp","area_id":"`+kitchen.ID+`"}`, &dev); code != http.StatusOK ||
		dev.Name != "Desk lamp" || dev.AreaID == nil || *dev.AreaID != kitchen.ID {
		t.Fatalf("device = %d %+v", code, dev)
	}
	var ent struct {
		Name             string
		AreaID           *string `json:"area_id"`
		Favorite, Hidden bool
		Icon             *string
	}
	k.JSON(http.MethodGet, "/api/v1/entities/"+light, "", &ent)
	if ent.Name != "Desk lamp" || ent.AreaID == nil || *ent.AreaID != kitchen.ID {
		t.Fatalf("entity after device edit = %+v", ent)
	}

	// Entity: favorite, icon, own area; null puts it back on the device's area.
	if code := k.JSON(http.MethodPatch, "/api/v1/entities/"+light, `{"favorite":true,"icon":"mdi:desk-lamp","area_id":"`+hall.ID+`"}`, &ent); code != http.StatusOK ||
		!ent.Favorite || *ent.Icon != "mdi:desk-lamp" || *ent.AreaID != hall.ID {
		t.Fatalf("entity = %d %+v", code, ent)
	}
	k.JSON(http.MethodPatch, "/api/v1/entities/"+light, `{"area_id":null,"icon":null}`, &ent)
	if *ent.AreaID != kitchen.ID || ent.Icon != nil {
		t.Fatalf("entity after null = %+v", ent)
	}
	var favs struct{ Entities []any }
	if k.JSON(http.MethodGet, "/api/v1/entities?favorite=true", "", &favs); len(favs.Entities) != 1 {
		t.Fatalf("favorites = %+v", favs)
	}

	// Deleting the device's area unassigns it.
	if code, _ := k.Do(http.MethodDelete, "/api/v1/areas/"+kitchen.ID, ""); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	k.JSON(http.MethodGet, "/api/v1/entities/"+light, "", &ent)
	if ent.AreaID != nil {
		t.Fatalf("entity area after delete = %v", *ent.AreaID)
	}

	// Errors.
	for _, c := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodPost, "/api/v1/areas", `{"name":""}`, http.StatusBadRequest},
		{http.MethodPost, "/api/v1/areas", `{"name":"x","extra":1}`, http.StatusBadRequest},
		{http.MethodPost, "/api/v1/areas", `[]`, http.StatusBadRequest},
		{http.MethodPut, "/api/v1/areas/order", `{"area_ids":[]}`, http.StatusBadRequest},
		{http.MethodPut, "/api/v1/areas/order", `{}`, http.StatusBadRequest},
		{http.MethodPatch, "/api/v1/areas/area_01JDZ8K3Q4R5S6T7V8W9X0Y1Z2", `{"name":"x"}`, http.StatusNotFound},
		{http.MethodDelete, "/api/v1/areas/area_01JDZ8K3Q4R5S6T7V8W9X0Y1Z2", ``, http.StatusNotFound},
		{http.MethodPatch, "/api/v1/devices/" + bulb, `{"area_id":"area_01JDZ8K3Q4R5S6T7V8W9X0Y1Z2"}`, http.StatusBadRequest},
		{http.MethodPatch, "/api/v1/devices/" + bulb, `{"area_id":"kitchen"}`, http.StatusBadRequest},
		{http.MethodPatch, "/api/v1/devices/" + bulb, `{"name":null}`, http.StatusBadRequest},
		{http.MethodPatch, "/api/v1/devices/0x00124b00000000ff", `{"name":"x"}`, http.StatusNotFound},
		{http.MethodPatch, "/api/v1/entities/" + light, `{"hidden":"yes"}`, http.StatusBadRequest},
		{http.MethodPatch, "/api/v1/entities/" + light, `{"name":7}`, http.StatusBadRequest},
		{http.MethodPatch, "/api/v1/entities/light.nope", `{"hidden":true}`, http.StatusNotFound},
	} {
		if code, body := k.Do(c.method, c.path, c.body); code != c.status {
			t.Errorf("%s %s %s = %d %s; want %d", c.method, c.path, c.body, code, body, c.status)
		}
	}
}

// FR-04: a removed device disappears and can be paired again.
func TestRemoveAndRepair(t *testing.T) {
	k := testkit.Start(t)
	k.Ready(1)
	k.WaitState(light, "off")

	if code, _ := k.Do(http.MethodDelete, "/api/v1/devices/0x00124b00000000ff", ""); code != http.StatusNotFound {
		t.Fatalf("unknown = %d", code)
	}
	if code, _ := k.Do(http.MethodDelete, "/api/v1/devices/"+bulb+"?force=maybe", ""); code != http.StatusBadRequest {
		t.Fatalf("bad force = %d", code)
	}
	if err := k.Sim.SetAvailable(bulb, false); err != nil {
		t.Fatal(err)
	}
	if code, _ := k.Do(http.MethodDelete, "/api/v1/devices/"+bulb, ""); code != http.StatusConflict {
		t.Fatalf("offline remove = %d", code)
	}
	if code, _ := k.Do(http.MethodDelete, "/api/v1/devices/"+bulb+"?force=true", ""); code != http.StatusNoContent {
		t.Fatalf("forced remove = %d", code)
	}
	if code, _ := k.Do(http.MethodGet, "/api/v1/devices/"+bulb, ""); code != http.StatusNotFound {
		t.Fatalf("after remove = %d", code)
	}
	if status := k.PairDevice(bulb); status != "ready" {
		t.Fatalf("re-paired status = %s", status)
	}
	k.WaitState(light, "off")
}
