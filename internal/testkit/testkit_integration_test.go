//go:build integration

package testkit_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/testkit"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	wait  = 2 * time.Second
	bulb  = "0x00124b0000000001"
	light = "light." + bulb + "_light"
)

func TestHealthAndSimulator(t *testing.T) {
	k := testkit.Start(t)

	var health struct {
		Status  string `json:"status"`
		UptimeS int    `json:"uptime_s"`
	}
	if code := k.JSON(http.MethodGet, "/health", "", &health); code != http.StatusOK || health.Status != "ok" {
		t.Fatalf("GET /health = %d %+v", code, health)
	}
	k.Clock.Advance(90 * time.Second)
	if k.JSON(http.MethodGet, "/health", "", &health); health.UptimeS != 90 {
		t.Fatalf("uptime after 90 s = %d", health.UptimeS)
	}
	if got := string(k.WaitTopic("thinha/z2m/bridge/state", wait)); got != `{"state":"online"}` {
		t.Fatalf("bridge/state = %s", got)
	}
}

func TestRESTEndToEnd(t *testing.T) {
	k := testkit.Start(t)
	k.Ready(1)

	var areas struct{ Areas []any }
	if code := k.JSON(http.MethodGet, "/api/v1/areas", "", &areas); code != http.StatusOK || len(areas.Areas) != 0 {
		t.Fatalf("areas = %d %+v", code, areas)
	}

	var devices struct {
		Devices []struct {
			ID, Name, Status string
			EntityIDs        []string `json:"entity_ids"`
		}
	}
	k.JSON(http.MethodGet, "/api/v1/devices", "", &devices)
	if len(devices.Devices) != 1 || devices.Devices[0].Name != "Simulated SIM-LIGHT-1" || devices.Devices[0].EntityIDs[0] != light {
		t.Fatalf("devices = %+v", devices)
	}
	k.JSON(http.MethodGet, "/api/v1/devices?status=removed", "", &devices)
	if len(devices.Devices) != 0 {
		t.Fatalf("removed = %+v", devices)
	}

	var dev struct {
		Entities []struct{ ID string }
	}
	if code := k.JSON(http.MethodGet, "/api/v1/devices/"+bulb, "", &dev); code != http.StatusOK || len(dev.Entities) != 2 { // the light and its hidden signal strength
		t.Fatalf("device = %d %+v", code, dev)
	}

	// The sim's initial report arrives as the entity's state.
	e := k.WaitState(light, "off")
	if e.Attributes["brightness_pct"] != 50 || e.Attributes["color_temp_kelvin"] != 2703 {
		t.Fatalf("attributes = %v", e.Attributes)
	}
	var ent struct {
		State      string
		Attributes map[string]any
	}
	k.JSON(http.MethodGet, "/api/v1/entities/"+light, "", &ent)
	if ent.State != "off" || ent.Attributes["supported_color_modes"] == nil {
		t.Fatalf("entity = %+v", ent)
	}
	var list struct{ Entities []any }
	k.JSON(http.MethodGet, "/api/v1/entities?domain=light&include_hidden=true&favorite=false", "", &list)
	if len(list.Entities) != 1 {
		t.Fatalf("entities = %+v", list)
	}

	// A command reaches the simulator, and the new state comes back.
	var acc struct {
		AcceptedAt string   `json:"accepted_at"`
		Notes      []string `json:"notes"`
	}
	code := k.JSON(http.MethodPost, "/api/v1/entities/"+light+"/command", `{"command":"turn_on","params":{"brightness_pct":100,"color_temp_kelvin":2000}}`, &acc)
	if code != http.StatusAccepted || len(acc.Notes) != 1 {
		t.Fatalf("command = %d %+v", code, acc)
	}
	e = k.WaitState(light, "on")
	if e.Attributes["brightness_pct"] != 100 || e.Attributes["color_temp_kelvin"] != 2203 {
		t.Fatalf("after command = %v", e.Attributes)
	}
	rec := k.Sim.Received()
	if len(rec) != 1 || rec[0].Payload["brightness"] != 254.0 || rec[0].Payload["color_temp"] != 454.0 {
		t.Fatalf("sim received %+v", rec)
	}

	var states struct {
		States []struct {
			EntityID string `json:"entity_id"`
		}
	}
	k.JSON(http.MethodGet, "/api/v1/states?entity_ids="+light+",light.0x0000000000000000_x", "", &states)
	if len(states.States) != 1 {
		t.Fatalf("states = %+v", states)
	}

	var zb struct {
		AdapterStatus string              `json:"adapter_status"`
		PermitJoin    struct{ Open bool } `json:"permit_join"`
		Coordinator   struct{ Family string }
	}
	k.JSON(http.MethodGet, "/api/v1/zigbee", "", &zb)
	if zb.AdapterStatus != "ready" || zb.PermitJoin.Open || zb.Coordinator.Family != "zstack" {
		t.Fatalf("zigbee = %+v", zb)
	}
}

func TestRESTErrors(t *testing.T) {
	k := testkit.Start(t)
	k.Ready(1)
	cases := []struct {
		method, path, body string
		status             int
		code               string
	}{
		{http.MethodGet, "/api/v1/devices/0x0000000000000009", "", 404, "not_found"},
		{http.MethodGet, "/api/v1/devices/nope", "", 404, "not_found"},
		{http.MethodGet, "/api/v1/devices?status=odd", "", 400, "validation_failed"},
		{http.MethodGet, "/api/v1/entities/light.nope", "", 404, "entity_not_found"},
		{http.MethodGet, "/api/v1/entities?favorite=maybe", "", 400, "validation_failed"},
		{http.MethodGet, "/api/v1/entities?area_id=kitchen", "", 400, "validation_failed"},
		{http.MethodGet, "/api/v1/states?entity_ids=Bad", "", 400, "validation_failed"},
		{http.MethodPost, "/api/v1/entities/" + light + "/command", `{"command":"fly"}`, 400, "validation_failed"},
		{http.MethodPost, "/api/v1/entities/" + light + "/command", `{"params":{}}`, 400, "validation_failed"},
		{http.MethodPost, "/api/v1/entities/" + light + "/command", `{"command":"turn_on","extra":1}`, 400, "validation_failed"},
		{http.MethodPost, "/api/v1/entities/" + light + "/command", `{"command":"turn_on","params":{"rgb":[1,2,3]}}`, 409, "not_supported"},
		{http.MethodPost, "/api/v1/entities/light.nope/command", `{"command":"turn_on"}`, 404, "entity_not_found"},
		{http.MethodPost, "/api/v1/zigbee/permit_join", `{"seconds":999}`, 400, "validation_failed"},
		{http.MethodPost, "/api/v1/zigbee/permit_join", `{"seconds":"x"}`, 400, "validation_failed"},
	}
	for _, c := range cases {
		code, body := k.Do(c.method, c.path, c.body)
		if code != c.status || !strings.Contains(string(body), `"code":"`+c.code+`"`) {
			t.Errorf("%s %s %s = %d %s; want %d %s", c.method, c.path, c.body, code, body, c.status, c.code)
		}
	}

	// Offline device, then the bridge down.
	if err := k.Sim.SetAvailable(bulb, false); err != nil {
		t.Fatal(err)
	}
	k.WaitState(light, "unavailable")
	if code, body := k.Do(http.MethodPost, "/api/v1/entities/"+light+"/command", `{"command":"toggle"}`); code != 409 || !strings.Contains(string(body), "entity_unavailable") {
		t.Fatalf("unavailable = %d %s", code, body)
	}
	if err := k.Sim.SetBridgeOnline(false); err != nil {
		t.Fatal(err)
	}
	k.Eventually("adapter down", func() bool { return k.Service.Zigbee().State == "down" })
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/entities/" + light + "/command", `{"command":"toggle"}`},
		{http.MethodPost, "/api/v1/zigbee/permit_join", ``},
		{http.MethodDelete, "/api/v1/zigbee/permit_join", ``},
	} {
		if code, body := k.Do(c.method, c.path, c.body); code != 503 || !strings.Contains(string(body), "adapter_unavailable") {
			t.Errorf("%s %s while down = %d %s", c.method, c.path, code, body)
		}
	}
}

func TestPairing(t *testing.T) {
	k := testkit.StartScenario(t, "scenarios/pairing-demo.json")
	k.Ready(0)
	const ieee = "0xa4c1380000000011"
	if status := k.PairDevice(ieee); status != "ready" {
		t.Fatalf("paired status = %s", status)
	}
	k.WaitState("switch."+ieee+"_switch", "off")

	var zb struct {
		PermitJoin struct {
			Open  bool
			Until *string
		} `json:"permit_join"`
	}
	k.JSON(http.MethodGet, "/api/v1/zigbee", "", &zb)
	if !zb.PermitJoin.Open || zb.PermitJoin.Until == nil {
		t.Fatalf("permit = %+v", zb)
	}
	var st struct{ Open bool }
	if code := k.JSON(http.MethodDelete, "/api/v1/zigbee/permit_join", "", &st); code != http.StatusOK || st.Open {
		t.Fatalf("stop = %d %+v", code, st)
	}
	k.Eventually("permit closed", func() bool { return !k.Service.Zigbee().PermitJoin })

	// The new switch is controllable.
	if code, body := k.Do(http.MethodPost, "/api/v1/entities/switch."+ieee+"_switch/command", `{"command":"toggle"}`); code != http.StatusAccepted {
		t.Fatalf("toggle = %d %s", code, body)
	}
	k.WaitState("switch."+ieee+"_switch", "on")
}

func TestContractCatchesDrift(t *testing.T) {
	c, err := testkit.LoadContract()
	if err != nil {
		t.Fatal(err)
	}
	bad, _ := json.Marshal(map[string]any{"areas": []any{map[string]any{"id": "x"}}})
	if err := c.Validate(http.MethodGet, "/api/v1/areas", 200, "application/json", bad); err == nil {
		t.Fatal("an invalid body passed CT-4")
	}
	if err := c.Validate(http.MethodGet, "/api/v1/areas", 418, "application/json", nil); err == nil {
		t.Fatal("an undocumented status passed CT-4")
	}
	if err := testkit.CheckErrorCode("application/problem+json", []byte(`{"code":"made_up"}`)); err == nil {
		t.Fatal("an undocumented code passed CT-6")
	}
}
