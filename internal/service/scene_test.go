package service

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/state"
)

func TestScenes(t *testing.T) {
	r := start(t)
	ctx := WithSystem(context.Background())
	r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == light })
	if _, err := r.svc.CreateHelper(ctx, json.RawMessage(`{"version":1,"type":"toggle","name":"Guests","slug":"guests"}`)); err != nil {
		t.Fatal(err)
	}

	bad := `{"version":1,"name":"Evening","targets":[{"entity":"light.nope","command":"turn_on"},{"entity":"` + swL + `","command":"dim"}]}`
	_, err := r.svc.CreateScene(ctx, json.RawMessage(bad))
	if got := fieldCodes(err); !slices.Equal(got, []string{"/targets/0/entity entity_not_found", "/targets/1/command enum"}) {
		t.Fatalf("invalid = %v (%v)", got, err)
	}

	doc := `{"version":1,"name":"Evening","targets":[
		{"entity":"` + light + `","command":"turn_on","params":{"brightness_pct":40}},
		{"entity":"` + light + `","command":"turn_on","params":{"color_temp_kelvin":2700}},
		{"entity":"` + swL + `","command":"turn_off"},
		{"entity":"toggle.guests","command":"turn_on"}]}`
	sc, err := r.svc.CreateScene(ctx, json.RawMessage(doc))
	if err != nil || len(sc.Doc.Targets) != 4 || len(sc.Problems) != 0 || string(sc.Raw[:12]) != `{"name":"Eve` {
		t.Fatalf("create = %+v, %v", sc, err)
	}
	failed, err := r.svc.ApplyScene(ctx, sc.ID)
	if err != nil || len(failed) != 0 {
		t.Fatalf("apply = %v, %v", failed, err)
	}
	r.ad.mu.Lock()
	var lightCmds []any
	for _, c := range r.ad.cmds {
		if c.DeviceID == bulb {
			lightCmds = append(lightCmds, c.Params)
		}
	}
	n := len(r.ad.cmds)
	r.ad.mu.Unlock()
	if n != 3 || len(lightCmds) != 2 || lightCmds[0].(map[string]any)["brightness_pct"] == nil {
		t.Fatalf("commands = %d, light in order = %v", n, lightCmds)
	}
	if st := r.state(t, "toggle.guests"); st.State != "on" {
		t.Fatalf("helper target = %v", st.State)
	}

	// A failing entity stops its own targets only.
	r.svc.states.SetAvailable(swL, false)
	failed, err = r.svc.ApplyScene(ctx, sc.ID)
	if err != nil || len(failed) != 1 || failed[0].EntityID != swL || errCode(failed[0].Err) != CodeEntityUnavailable {
		t.Fatalf("partial = %+v, %v", failed, err)
	}
	r.ad.set(func(f *fakeAdapter) { f.status.State = adapter.StatusStarting })
	if _, err := r.svc.ApplyScene(ctx, sc.ID); errCode(err) != CodeAdapterUnavailable {
		t.Fatalf("adapter down = %v", err)
	}
	r.ad.set(func(f *fakeAdapter) { f.status.State = adapter.StatusReady })
	if _, err := r.svc.ApplyScene(ctx, "scn_nope"); errCode(err) != CodeNotFound {
		t.Fatalf("apply unknown = %v", err)
	}

	replaced, err := r.svc.ReplaceScene(ctx, sc.ID, json.RawMessage(`{"version":1,"name":"Night","targets":[{"entity":"`+light+`","command":"turn_off"}]}`))
	if err != nil || replaced.Doc.Name != "Night" || !replaced.Created.Equal(sc.Created) {
		t.Fatalf("replace = %+v, %v", replaced, err)
	}
	if _, err := r.svc.ReplaceScene(ctx, "scn_nope", json.RawMessage(`{"version":1,"name":"x","targets":[{"entity":"`+light+`","command":"turn_off"}]}`)); errCode(err) != CodeNotFound {
		t.Fatalf("replace unknown = %v", err)
	}

	// Removing the device makes its targets problems.
	if err := r.svc.RemoveDevice(ctx, bulb, true); err != nil {
		t.Fatal(err)
	}
	got, _ := r.svc.Scene(sc.ID)
	if len(got.Problems) != 1 || got.Problems[0].Path != "/targets/0/entity" || got.Problems[0].Code != CodeEntityNotFound {
		t.Fatalf("problems = %+v", got.Problems)
	}
	if all := r.svc.Scenes(); len(all) != 1 {
		t.Fatalf("scenes = %+v", all)
	}

	// The scenes survive a restart.
	again := New(Options{Registry: r.svc.reg, States: r.svc.states, Adapter: r.ad, Clock: r.clk, DB: r.svc.db})
	if err := again.LoadScenes(ctx); err != nil {
		t.Fatal(err)
	}
	if s, ok := again.Scene(sc.ID); !ok || s.Doc.Name != "Night" {
		t.Fatalf("reloaded = %+v", s)
	}

	if err := r.svc.DeleteScene(ctx, sc.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.DeleteScene(ctx, sc.ID); errCode(err) != CodeNotFound {
		t.Fatalf("delete twice = %v", err)
	}
}

func TestCaptureScene(t *testing.T) {
	r := start(t)
	ctx := WithSystem(context.Background())
	r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == cont })
	r.send(adapter.Event{Kind: adapter.EventState, DeviceID: bulb, Values: []adapter.Value{{Key: "light", State: "on",
		Attributes: map[string]any{"brightness_pct": 60.0, "color_mode": "color_temp", "color_temp_kelvin": 3000.0}}}})
	r.send(adapter.Event{Kind: adapter.EventState, DeviceID: sw, Values: []adapter.Value{{Key: "switch_left", State: "off"}}})
	// both reports applied: the switch's is sent second
	r.until(t, state.EventStateChanged, func(ev state.Event) bool {
		e, ok := r.svc.Entity(swL)
		return ok && ev.EntityID == swL && e.State == "off"
	})
	r.svc.states.SetAvailable(swR, false)

	doc, skipped, err := r.svc.CaptureScene(ctx, " Movie ", []string{light, swL, swR, cont, "light.nope"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"name":"Movie","targets":[{"command":"turn_on","entity":"` + light + `","params":{"brightness_pct":60,"color_temp_kelvin":3000}},` +
		`{"command":"turn_off","entity":"` + swL + `"}],"version":1}`
	if string(doc) != want {
		t.Fatalf("doc =\n%s\nwant\n%s", doc, want)
	}
	if !slices.Equal(skipped, []Skipped{{swR, "unavailable"}, {cont, "no_commands"}, {"light.nope", CodeEntityNotFound}}) {
		t.Fatalf("skipped = %+v", skipped)
	}
	if _, err := r.svc.CreateScene(ctx, doc); err != nil {
		t.Fatalf("captured doc doesn't save: %v", err)
	}
	if _, _, err := r.svc.CaptureScene(ctx, "x", []string{cont}); errCode(err) != CodeValidation {
		t.Fatalf("nothing = %v", err)
	}
	if _, _, err := r.svc.CaptureScene(ctx, "", []string{light}); errCode(err) != CodeValidation {
		t.Fatalf("no name = %v", err)
	}
}

func TestCaptureDomains(t *testing.T) {
	e := func(domain string, st any, attrs map[string]any) Entity {
		v := Entity{State: st, Attributes: attrs}
		v.ID, v.Domain = domain+".x", domain
		return v
	}
	for name, tc := range map[string]struct {
		e    Entity
		want string
	}{
		"light off":    {e("light", "off", nil), `[{"command":"turn_off","entity":"light.x"}]`},
		"light rgb":    {e("light", "on", map[string]any{"color_mode": "rgb", "rgb": []any{1, 2, 3}}), `[{"command":"turn_on","entity":"light.x","params":{"rgb":[1,2,3]}}]`},
		"toggle on":    {e("toggle", "on", nil), `[{"command":"turn_on","entity":"toggle.x"}]`},
		"cover pos":    {e("cover", "open", map[string]any{"supports_position": true, "position": 30}), `[{"command":"set_position","entity":"cover.x","params":{"position":30}}]`},
		"cover closed": {e("cover", "closing", nil), `[{"command":"close","entity":"cover.x"}]`},
		"cover open":   {e("cover", "open", nil), `[{"command":"open","entity":"cover.x"}]`},
		"climate": {e("climate", "heat", map[string]any{"target_temperature": 21.5}),
			`[{"command":"set_mode","entity":"climate.x","params":{"mode":"heat"}},{"command":"set_temperature","entity":"climate.x","params":{"temperature":21.5}}]`},
		"climate ac": {e("climate", "cool", map[string]any{"target_temperature": nil, "fan_mode": "high", "swing_mode": "stopped"}),
			`[{"command":"set_mode","entity":"climate.x","params":{"mode":"cool"}},{"command":"set_fan_mode","entity":"climate.x","params":{"fan_mode":"high"}},{"command":"set_swing_mode","entity":"climate.x","params":{"swing_mode":"stopped"}}]`},
		"climate off": {e("climate", "off", map[string]any{"target_temperature": 21.5}), `[{"command":"set_mode","entity":"climate.x","params":{"mode":"off"}}]`},
		"sensor":      {e("sensor", 20.0, nil), `null`},
	} {
		got, _ := json.Marshal(capture(tc.e))
		if string(got) != tc.want {
			t.Errorf("%s = %s, want %s", name, got, tc.want)
		}
	}
}
