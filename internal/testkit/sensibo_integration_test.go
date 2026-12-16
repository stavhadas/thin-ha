//go:build integration

package testkit_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter/sensibo"
	"github.com/stavhadas/thin-ha/internal/testkit"
)

// TestSensibo runs the Sensibo adapter beside Zigbee through the API: the
// API key is set, the ACs are added when pairing opens, controlled with
// the climate commands, go offline, and are removed (decision 0014).
func TestSensibo(t *testing.T) {
	k := testkit.StartScenario(t, "scenarios/sensibo-demo.json")
	k.Ready(1)
	office := sensibo.DeviceID("JisXKeqk")
	climate := "climate." + office + "_climate"

	type adapterView struct {
		Name          string  `json:"name"`
		AdapterStatus string  `json:"adapter_status"`
		Reason        *string `json:"reason"`
		Credential    *struct {
			Set bool `json:"set"`
		} `json:"credential"`
	}
	sensiboView := func() adapterView {
		var list struct {
			Adapters []adapterView `json:"adapters"`
		}
		k.JSON(http.MethodGet, "/api/v1/adapters", "", &list)
		for _, a := range list.Adapters {
			if a.Name == "sensibo" {
				return a
			}
		}
		t.Fatal("no sensibo adapter listed")
		return adapterView{}
	}
	k.Eventually("sensibo waits for a key", func() bool {
		a := sensiboView()
		return a.AdapterStatus == "down" && a.Reason != nil && *a.Reason == "no_credential" && a.Credential != nil && !a.Credential.Set
	})

	// A refused key is a validation error; the right one is stored.
	if code, body := k.Do(http.MethodPut, "/api/v1/adapters/sensibo/credential", `{"secret":"wrong"}`); code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
		t.Fatalf("wrong key = %d %s", code, body)
	}
	if code, body := k.Do(http.MethodPut, "/api/v1/adapters/zigbee/credential", `{"secret":"x"}`); code < 400 {
		t.Fatalf("zigbee credential = %d %s", code, body)
	}
	if code, body := k.Do(http.MethodPut, "/api/v1/adapters/sensibo/credential", `{"secret":"`+testkit.SensiboKey+`"}`); code != http.StatusNoContent {
		t.Fatalf("set key = %d %s", code, body)
	}
	k.Eventually("sensibo ready", func() bool {
		a := sensiboView()
		return a.AdapterStatus == "ready" && a.Credential.Set
	})

	// Pairing adds the pods of the account.
	if code, body := k.Do(http.MethodPost, "/api/v1/zigbee/permit_join", `{"seconds":60}`); code != http.StatusOK {
		t.Fatalf("permit_join = %d %s", code, body)
	}
	k.Eventually("AC added and online", func() bool {
		e, ok := k.Service.Entity(climate)
		return ok && e.Available && e.State == "off"
	})
	var dev struct {
		Name    string `json:"name"`
		Adapter string `json:"adapter"`
	}
	if code := k.JSON(http.MethodGet, "/api/v1/devices/"+office, "", &dev); code != http.StatusOK || dev.Adapter != "sensibo" || dev.Name != "Office" {
		t.Fatalf("device = %d %+v", code, dev)
	}
	if e, ok := k.Service.Entity("sensor." + office + "_temperature"); !ok || e.State != 21.5 {
		t.Fatalf("temperature = %+v", e)
	}

	// Commands are merged for a second and then sent; the request returns
	// once Sensibo has the state.
	command := func(body string) (int, []byte) {
		type res struct {
			code int
			body []byte
		}
		ch := make(chan res, 1)
		go func() {
			c, b := k.Do(http.MethodPost, "/api/v1/entities/"+climate+"/command", body)
			ch <- res{c, b}
		}()
		for {
			select {
			case r := <-ch:
				return r.code, r.body
			case <-time.After(20 * time.Millisecond):
				k.Clock.Advance(sensibo.DefaultCoalesce)
			}
		}
	}
	if code, body := command(`{"command":"set_mode","params":{"mode":"cool"}}`); code != http.StatusAccepted {
		t.Fatalf("set_mode = %d %s", code, body)
	}
	if code, body := command(`{"command":"set_fan_mode","params":{"fan_mode":"high"}}`); code != http.StatusAccepted {
		t.Fatalf("set_fan_mode = %d %s", code, body)
	}
	if code, body := command(`{"command":"set_fan_mode","params":{"fan_mode":"turbo"}}`); code != http.StatusUnprocessableEntity && code != http.StatusConflict && code != http.StatusBadRequest {
		t.Fatalf("unknown fan mode = %d %s", code, body)
	}
	k.Eventually("AC cooling on high", func() bool {
		e, _ := k.Service.Entity(climate)
		return e.State == "cool" && e.Attributes["fan_mode"] == "high" && e.Attributes["fan_modes"] != nil && e.Attributes["hvac_modes"] != nil
	})
	if st := k.SensiboAPI.Pod("JisXKeqk"); st["on"] != true || st["mode"] != "cool" || st["fanLevel"] != "high" {
		t.Fatalf("pod = %v", st)
	}

	// The pod drops off Sensibo: unavailable at the next poll.
	k.SensiboAPI.SetAlive("JisXKeqk", false)
	k.Eventually("AC unavailable", func() bool {
		k.Clock.Advance(sensibo.DefaultPollEvery)
		e, _ := k.Service.Entity(climate)
		return !e.Available
	})
	if code, body := k.Do(http.MethodPost, "/api/v1/entities/"+climate+"/command", `{"command":"set_mode","params":{"mode":"off"}}`); code != http.StatusConflict {
		t.Fatalf("command while offline = %d %s", code, body)
	}

	if code, body := k.Do(http.MethodDelete, "/api/v1/devices/"+office, ""); code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", code, body)
	}
	if code, body := k.Do(http.MethodDelete, "/api/v1/adapters/sensibo/credential", ""); code != http.StatusNoContent {
		t.Fatalf("remove key = %d %s", code, body)
	}
	k.Eventually("sensibo down again", func() bool { return sensiboView().AdapterStatus == "down" })
}
