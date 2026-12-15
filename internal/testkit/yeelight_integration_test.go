//go:build integration

package testkit_test

import (
	"net/http"
	"testing"

	"github.com/stavhadas/thin-ha/internal/testkit"
)

const (
	ceilID   = "0x00000000267f5344"
	bulbID   = "0x00000000158ae1e4"
	ceilMain = "light." + ceilID + "_light"
	ceilAmb  = "light." + ceilID + "_ambient"
	yeeBulb  = "light." + bulbID + "_light"
	zbLight  = "light.0x00124b0000000001_light"
)

// TestYeelight runs Zigbee and Yeelight side by side through the API: the
// Yeelights are added when pairing opens, controlled, go offline, and are
// removed (decision 0013).
func TestYeelight(t *testing.T) {
	k := testkit.StartScenario(t, "scenarios/yeelight-demo.json")
	k.Ready(1)

	var list struct {
		Adapters []struct {
			Name          string `json:"name"`
			AdapterStatus string `json:"adapter_status"`
		} `json:"adapters"`
	}
	k.Eventually("both adapters ready", func() bool {
		k.JSON(http.MethodGet, "/api/v1/adapters", "", &list)
		return len(list.Adapters) == 2 && list.Adapters[0].Name == "zigbee" && list.Adapters[1].Name == "yeelight" &&
			list.Adapters[0].AdapterStatus == "ready" && list.Adapters[1].AdapterStatus == "ready"
	})
	if _, ok := k.Service.Device(ceilID); ok {
		t.Fatal("Yeelight added before pairing")
	}

	// Pairing adds the Yeelights found on the LAN.
	if code, body := k.Do(http.MethodPost, "/api/v1/zigbee/permit_join", `{"seconds":60}`); code != http.StatusOK {
		t.Fatalf("permit_join = %d %s", code, body)
	}
	k.Eventually("Yeelights added and online", func() bool {
		a, okA := k.Service.Entity(ceilAmb)
		b, okB := k.Service.Entity(yeeBulb)
		return okA && okB && a.Available && b.Available
	})
	var dev struct {
		Adapter      string  `json:"adapter"`
		Manufacturer *string `json:"manufacturer"`
		Model        *string `json:"model"`
	}
	if code := k.JSON(http.MethodGet, "/api/v1/devices/"+ceilID, "", &dev); code != http.StatusOK || dev.Adapter != "yeelight" ||
		dev.Model == nil || *dev.Model != "ceilb" {
		t.Fatalf("device = %d %+v", code, dev)
	}

	// Commands go to the right device and its state comes back.
	if code, body := k.Do(http.MethodPost, "/api/v1/entities/"+ceilMain+"/command",
		`{"command":"turn_on","params":{"brightness_pct":30,"color_temp_kelvin":3000}}`); code != http.StatusAccepted {
		t.Fatalf("command = %d %s", code, body)
	}
	e := k.WaitState(ceilMain, "on")
	k.Eventually("brightness reported", func() bool {
		e, _ = k.Service.Entity(ceilMain)
		return e.Attributes["brightness_pct"] == 30 && e.Attributes["color_temp_kelvin"] == 3000
	})
	if got := k.Yeelights[ceilID].Prop("bright"); got != "30" {
		t.Fatalf("device brightness = %s", got)
	}
	if code, body := k.Do(http.MethodPost, "/api/v1/entities/"+ceilAmb+"/command",
		`{"command":"turn_on","params":{"rgb":[0,0,255]}}`); code != http.StatusAccepted {
		t.Fatalf("ambient = %d %s", code, body)
	}
	k.WaitState(ceilAmb, "on")
	if got := k.Yeelights[ceilID].Prop("bg_rgb"); got != "255" {
		t.Fatalf("ambient rgb = %s", got)
	}
	// The ceiling light's white light has no colour.
	if code, _ := k.Do(http.MethodPost, "/api/v1/entities/"+ceilMain+"/command", `{"command":"turn_on","params":{"rgb":[1,2,3]}}`); code != http.StatusConflict {
		t.Fatalf("rgb on a white light = %d", code)
	}
	// Zigbee still works next to it.
	if code, body := k.Do(http.MethodPost, "/api/v1/entities/"+zbLight+"/command", `{"command":"turn_on"}`); code != http.StatusAccepted {
		t.Fatalf("zigbee command = %d %s", code, body)
	}
	k.WaitState(zbLight, "on")

	// A power cut makes it unavailable.
	k.Yeelights[bulbID].Stop()
	k.Eventually("bulb unavailable", func() bool {
		e, _ := k.Service.Entity(yeeBulb)
		return !e.Available
	})
	if code, _ := k.Do(http.MethodPost, "/api/v1/entities/"+yeeBulb+"/command", `{"command":"toggle"}`); code != http.StatusConflict {
		t.Fatalf("command to an offline bulb = %d", code)
	}

	// Removing a Yeelight forgets it.
	if code, body := k.Do(http.MethodDelete, "/api/v1/devices/"+ceilID, ""); code != http.StatusNoContent {
		t.Fatalf("remove = %d %s", code, body)
	}
	if _, ok := k.Service.Device(ceilID); ok {
		t.Fatal("still in the registry")
	}
}
