//go:build integration

package testkit_test

import (
	"net/http"
	"testing"

	"github.com/stavhadas/thin-ha/internal/testkit"
)

type linkRecord struct {
	ID       string
	Paused   bool
	Document struct {
		Name     string
		Entities []string
		Buttons  []struct {
			Entity    string
			EventType string `json:"event_type"`
		}
	}
}

// TestLinkedDevices links two TS0011 switches and a light, then pairs a
// TS0044 press with them, through the API, adapter and simulator
// (rule-format §11).
func TestLinkedDevices(t *testing.T) {
	const (
		a   = "0xa4c1380000000001"
		b   = "0xa4c1380000000002"
		btn = "0xa4c1380000000005"
		sa  = "switch." + a + "_switch"
		sb  = "switch." + b + "_switch"
		act = "event." + btn + "_action"
	)
	k := testkit.StartScenario(t, "scenarios/rig-like.json")
	k.Ready(7)
	k.WaitState(sa, "off")
	k.WaitState(sb, "off")
	k.WaitState(light, "off")

	code, body, h := k.DoWith(http.MethodPost, "/api/v1/links",
		`{"version":1,"name":"Hall","entities":["`+sa+`","`+sb+`","`+light+`"]}`, nil)
	if code != http.StatusCreated || h.Get("ETag") == "" {
		t.Fatalf("create = %d %s", code, body)
	}
	if code, _ := k.Do(http.MethodPost, "/api/v1/links", `{"version":1,"name":"x","entities":["`+sb+`","`+sa+`"]}`); code != http.StatusBadRequest {
		t.Fatalf("second link with the same entities = %d", code)
	}
	var list struct{ Links []linkRecord }
	if k.JSON(http.MethodGet, "/api/v1/links", "", &list); len(list.Links) != 1 {
		t.Fatalf("links = %+v", list)
	}
	l := list.Links[0]

	// A switch turned by hand: the other switch and the light follow.
	if err := k.Sim.Report(a, map[string]any{"state": "ON"}); err != nil {
		t.Fatal(err)
	}
	k.WaitState(sb, "on")
	k.WaitState(light, "on")

	// A button press toggles them: one is on, so all turn off.
	code, _, h = k.DoWith(http.MethodGet, "/api/v1/links/"+l.ID, "", nil)
	if code != http.StatusOK {
		t.Fatalf("get = %d", code)
	}
	etag := h.Get("ETag")
	doc := `{"version":1,"name":"Hall","entities":["` + sa + `","` + sb + `","` + light + `"],
	 "buttons":[{"entity":"` + act + `","event_type":"1_single"}]}`
	if code, body, _ := k.DoWith(http.MethodPut, "/api/v1/links/"+l.ID, doc, map[string]string{"If-Match": etag}); code != http.StatusOK {
		t.Fatalf("replace = %d %s", code, body)
	}
	if code, _, _ := k.DoWith(http.MethodPut, "/api/v1/links/"+l.ID, doc, map[string]string{"If-Match": etag}); code != http.StatusPreconditionFailed {
		t.Fatalf("stale replace = %d", code)
	}
	k.Clock.Advance(3e9) // past the settling window
	if err := k.Sim.Report(btn, map[string]any{"action": "2_single"}); err != nil {
		t.Fatal(err)
	}
	if err := k.Sim.Report(btn, map[string]any{"action": "1_single"}); err != nil {
		t.Fatal(err)
	}
	k.WaitState(sa, "off")
	k.WaitState(sb, "off")
	k.WaitState(light, "off")

	if code, _ := k.Do(http.MethodDelete, "/api/v1/links/"+l.ID, ""); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if code, _ := k.Get("/api/v1/links/" + l.ID); code != http.StatusNotFound {
		t.Fatalf("get deleted = %d", code)
	}
}
