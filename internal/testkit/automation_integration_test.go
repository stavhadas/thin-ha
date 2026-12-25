//go:build integration

package testkit_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stavhadas/thin-ha/internal/automation"
	"github.com/stavhadas/thin-ha/internal/testkit"
)

// TestAutomationAToB is the M1 exit rule against the simulated rig, now
// saved through the API: switch A turning on turns switch B on, through the
// adapter and the simulator. The record, trace and run endpoints follow.
func TestAutomationAToB(t *testing.T) {
	const (
		a  = "0xa4c1380000000001"
		b  = "0xa4c1380000000002"
		sa = "switch." + a + "_switch"
		sb = "switch." + b + "_switch"
	)
	k := testkit.StartScenario(t, "scenarios/rig-like.json")
	k.Ready(7)
	k.WaitState(sa, "off")
	k.WaitState(sb, "off")

	var v struct {
		Valid  bool
		Errors []struct{ Path, Code string }
	}
	if k.JSON(http.MethodPost, "/api/v1/automations/validate", `{"version":1,"name":"x","triggers":[],"actions":[]}`, &v); v.Valid || len(v.Errors) == 0 {
		t.Fatalf("validate = %+v", v)
	}
	if k.JSON(http.MethodPost, "/api/v1/automations/validate", `nope`, &v); v.Valid {
		t.Fatalf("validate garbage = %+v", v)
	}
	if code, _ := k.Do(http.MethodPost, "/api/v1/automations", `{"version":1}`); code != http.StatusBadRequest {
		t.Fatalf("invalid = %d", code)
	}
	id := k.CreateAutomation(`{"version":1,"name":"A to B",
	 "triggers":[{"type":"state","entity":"` + sa + `","from":"off","to":"on"}],
	 "actions":[{"type":"command","entity":"` + sb + `","command":"turn_on"}]}`)

	if err := k.Sim.Report(a, map[string]any{"state": "ON"}); err != nil {
		t.Fatal(err)
	}
	if tr := k.Trace(); tr.Result != automation.ResultCompleted {
		t.Fatalf("trace = %+v", tr)
	}
	k.WaitState(sb, "on")

	code, body := k.Do(http.MethodGet, "/api/v1/automations/"+id+"/trace", "")
	if code != http.StatusOK || !strings.Contains(string(body), `"result":"completed"`) {
		t.Fatalf("trace = %d %s", code, body)
	}
	code, body, h := k.DoWith(http.MethodGet, "/api/v1/automations/"+id, "", nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"last_result":"completed"`) {
		t.Fatalf("record = %d %s", code, body)
	}
	etag := h.Get("ETag")
	if code, body, _ := k.DoWith(http.MethodPatch, "/api/v1/automations/"+id, `{"enabled":false}`, map[string]string{"If-Match": etag}); code != http.StatusOK || !strings.Contains(string(body), `"enabled":false`) {
		t.Fatalf("disable = %d %s", code, body)
	}
	if code, _, _ := k.DoWith(http.MethodPut, "/api/v1/automations/"+id, `{"version":1,"name":"x","triggers":[{"type":"time","at":"07:00"}],"actions":[{"type":"delay","duration":"1s"}]}`,
		map[string]string{"If-Match": etag}); code != http.StatusPreconditionFailed {
		t.Fatalf("stale replace = %d", code)
	}
	var run struct {
		RunID string `json:"run_id"`
	}
	if code := k.JSON(http.MethodPost, "/api/v1/automations/"+id+"/run", "", &run); code != http.StatusAccepted || run.RunID == "" {
		t.Fatalf("run = %d %+v", code, run)
	}
	if tr := k.Trace(); tr.RunID != run.RunID || tr.Trigger["type"] != "manual" {
		t.Fatalf("manual = %+v", tr)
	}
	if code := k.JSON(http.MethodPost, "/api/v1/automations/"+id+"/run", `{"check_conditions":true}`, &run); code != http.StatusAccepted {
		t.Fatalf("run checked = %d", code)
	}
	k.Trace()
	var list struct{ Automations []map[string]any }
	if k.JSON(http.MethodGet, "/api/v1/automations", "", &list); len(list.Automations) != 1 {
		t.Fatalf("list = %+v", list)
	}
	if code, _ := k.Do(http.MethodDelete, "/api/v1/automations/"+id, ""); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if code, _ := k.Do(http.MethodGet, "/api/v1/automations/"+id+"/trace", ""); code != http.StatusNotFound {
		t.Fatalf("trace after delete = %d", code)
	}
}

// TestAutomationDoorLight: the document the entity page saves for "keep on 0
// minutes after closing", from a simulated contact sensor to a switch. The
// stay-on time is tested on a fake clock in internal/automation.
func TestAutomationDoorLight(t *testing.T) {
	const (
		door  = "0x00158d0000000001"
		light = "0xa4c1380000000001"
		ed    = "binary_sensor." + door + "_contact"
		el    = "switch." + light + "_switch"
	)
	k := testkit.StartScenario(t, "scenarios/rig-like.json")
	k.Ready(7)
	k.WaitState(ed, "off")
	k.WaitState(el, "off")
	k.CreateAutomation(`{"version":1,"name":"Door light","enabled":true,"mode":"restart",
	 "triggers":[{"type":"state","entity":"` + ed + `","to":"on"}],
	 "conditions":[{"type":"state","entity":"` + el + `","is":"off"}],
	 "actions":[{"type":"command","entity":"` + el + `","command":"turn_on"},
	  {"type":"wait","until":{"type":"state","entity":"` + ed + `","is":"off"},"timeout":"24h","on_timeout":"continue"},
	  {"type":"command","entity":"` + el + `","command":"turn_off"}]}`)
	contact := func(closed bool) {
		t.Helper()
		if err := k.Sim.Report(door, map[string]any{"contact": closed}); err != nil {
			t.Fatal(err)
		}
	}
	contact(false)
	k.WaitState(el, "on")
	contact(true)
	if tr := k.Trace(); tr.Result != automation.ResultCompleted {
		t.Fatalf("trace = %+v", tr)
	}
	k.WaitState(el, "off")

	// Turned on by hand first: the door leaves it on.
	if err := k.Sim.Report(light, map[string]any{"state": "ON"}); err != nil {
		t.Fatal(err)
	}
	k.WaitState(el, "on")
	contact(false)
	if tr := k.Trace(); tr.Result != automation.ResultConditionsFailed {
		t.Fatalf("already on = %+v", tr)
	}
	contact(true)
	k.WaitState(ed, "off")
	k.WaitState(el, "on")
}
