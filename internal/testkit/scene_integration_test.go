//go:build integration

package testkit_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/testkit"
)

// TestScenesAndHelpers builds a helper and a scene through the API, applies
// the scene to the simulator's light and checks the inbox (FR-26, FR-37,
// rule-format §7, §8).
func TestScenesAndHelpers(t *testing.T) {
	k := testkit.StartScenario(t, "scenarios/rig-like.json")
	k.Ready(7)
	k.WaitState(light, "off")

	// Helpers.
	if code, body := k.Do(http.MethodPost, "/api/v1/helpers", `{"version":1,"type":"toggle","name":"Guests","slug":"guests"}`); code != http.StatusCreated {
		t.Fatalf("create toggle = %d %s", code, body)
	}
	if code, _ := k.Do(http.MethodPost, "/api/v1/helpers", `{"version":1,"type":"toggle","name":"Again","slug":"guests"}`); code != http.StatusConflict {
		t.Fatalf("slug taken = %d", code)
	}
	if code, body := k.Do(http.MethodPost, "/api/v1/helpers", `{"version":1,"type":"timer","name":"Tea","slug":"tea","default_duration":"3m"}`); code != http.StatusCreated {
		t.Fatalf("create timer = %d %s", code, body)
	}
	var helpers struct {
		Helpers []struct {
			EntityID string `json:"entity_id"`
		}
	}
	if k.JSON(http.MethodGet, "/api/v1/helpers", "", &helpers); len(helpers.Helpers) != 2 {
		t.Fatalf("helpers = %+v", helpers)
	}
	if code, body := k.Do(http.MethodPatch, "/api/v1/helpers/timer.tea", `{"default_duration":"4m"}`); code != http.StatusOK || !strings.Contains(string(body), `"4m"`) {
		t.Fatalf("patch = %d %s", code, body)
	}
	if code, _ := k.Do(http.MethodPatch, "/api/v1/helpers/timer.tea", `{"initial":"on"}`); code != http.StatusBadRequest {
		t.Fatalf("toggle setting on a timer = %d", code)
	}
	if code, body := k.Do(http.MethodPost, "/api/v1/entities/timer.tea/command", `{"command":"start"}`); code != http.StatusAccepted {
		t.Fatalf("start = %d %s", code, body)
	}
	k.WaitState("timer.tea", "active")
	var tea struct {
		State      string
		Attributes map[string]any
	}
	if k.JSON(http.MethodGet, "/api/v1/entities/timer.tea", "", &tea); tea.Attributes["duration"] != "4m" {
		t.Fatalf("timer = %+v", tea)
	}
	k.Clock.Advance(4 * time.Minute)
	k.WaitState("timer.tea", "idle")

	// Scenes: capture, save, apply.
	if code, body := k.Do(http.MethodPost, "/api/v1/entities/"+light+"/command", `{"command":"turn_on","params":{"brightness_pct":40}}`); code != http.StatusAccepted {
		t.Fatalf("turn on = %d %s", code, body)
	}
	k.WaitState(light, "on")
	var captured struct {
		Document map[string]any
		Skipped  []struct{ EntityID, Reason string }
	}
	if code := k.JSON(http.MethodPost, "/api/v1/scenes/capture", `{"name":"Evening","entity_ids":["`+light+`","toggle.guests"]}`, &captured); code != http.StatusOK {
		t.Fatalf("capture = %d", code)
	}
	if n := len(captured.Document["targets"].([]any)); n != 2 {
		t.Fatalf("captured = %+v", captured)
	}
	code, body, h := k.DoWith(http.MethodPost, "/api/v1/scenes",
		`{"version":1,"name":"Evening","targets":[{"entity":"`+light+`","command":"turn_on","params":{"brightness_pct":40}},{"entity":"toggle.guests","command":"turn_on"}]}`, nil)
	if code != http.StatusCreated || h.Get("ETag") == "" {
		t.Fatalf("create scene = %d %s", code, body)
	}
	var scenes struct{ Scenes []struct{ ID string } }
	k.JSON(http.MethodGet, "/api/v1/scenes", "", &scenes)
	id := scenes.Scenes[0].ID
	if code, body := k.Do(http.MethodPost, "/api/v1/entities/"+light+"/command", `{"command":"turn_off"}`); code != http.StatusAccepted {
		t.Fatalf("turn off = %d %s", code, body)
	}
	k.WaitState(light, "off")
	if code, body := k.Do(http.MethodPost, "/api/v1/scenes/"+id+"/apply", ""); code != http.StatusOK || !strings.Contains(string(body), `"failed":[]`) {
		t.Fatalf("apply = %d %s", code, body)
	}
	k.WaitState(light, "on")
	k.WaitState("toggle.guests", "on")

	code, _, h = k.DoWith(http.MethodGet, "/api/v1/scenes/"+id, "", nil)
	etag := h.Get("ETag")
	night := `{"version":1,"name":"Night","targets":[{"entity":"` + light + `","command":"turn_off"}]}`
	if code != http.StatusOK {
		t.Fatalf("get scene = %d", code)
	}
	if code, body, _ := k.DoWith(http.MethodPut, "/api/v1/scenes/"+id, night, map[string]string{"If-Match": etag}); code != http.StatusOK {
		t.Fatalf("replace = %d %s", code, body)
	}
	if code, _, _ := k.DoWith(http.MethodPut, "/api/v1/scenes/"+id, night, map[string]string{"If-Match": etag}); code != http.StatusPreconditionFailed {
		t.Fatalf("stale replace = %d", code)
	}
	if code, _ := k.Do(http.MethodPost, "/api/v1/scenes", `{"version":1,"name":"x","targets":[]}`); code != http.StatusBadRequest {
		t.Fatalf("empty scene = %d", code)
	}
	if code, _ := k.Do(http.MethodDelete, "/api/v1/scenes/"+id, ""); code != http.StatusNoContent {
		t.Fatalf("delete scene = %d", code)
	}
	if code, _ := k.Do(http.MethodPost, "/api/v1/scenes/"+id+"/apply", ""); code != http.StatusNotFound {
		t.Fatalf("apply deleted = %d", code)
	}
	if code, _ := k.Do(http.MethodDelete, "/api/v1/helpers/toggle.guests", ""); code != http.StatusNoContent {
		t.Fatalf("delete helper = %d", code)
	}
	if code, _ := k.Do(http.MethodGet, "/api/v1/entities/toggle.guests", ""); code != http.StatusNotFound {
		t.Fatalf("helper entity after delete = %d", code)
	}

	// The inbox.
	ctx := service.WithSource(context.Background(), service.Source{Kind: "automation", ID: "aut_01J0000000000000000000000A"})
	for _, title := range []string{"First", "Second", "Third"} {
		if _, err := k.Service.Notify(ctx, title, "body"); err != nil {
			t.Fatal(err)
		}
		k.Clock.Advance(time.Millisecond)
	}
	type page struct {
		Items []struct {
			ID, Title string
			Read      bool
		}
		UnreadCount int     `json:"unread_count"`
		NextCursor  *string `json:"next_cursor"`
	}
	var p1 page
	if k.JSON(http.MethodGet, "/api/v1/notifications?limit=2", "", &p1); len(p1.Items) != 2 || p1.Items[0].Title != "Third" ||
		p1.UnreadCount != 3 || p1.NextCursor == nil {
		t.Fatalf("page 1 = %+v", p1)
	}
	var p2 page
	if k.JSON(http.MethodGet, "/api/v1/notifications?limit=2&cursor="+*p1.NextCursor, "", &p2); len(p2.Items) != 1 || p2.Items[0].Title != "First" || p2.NextCursor != nil {
		t.Fatalf("page 2 = %+v", p2)
	}
	if code, body := k.Do(http.MethodPatch, "/api/v1/notifications/"+p2.Items[0].ID, `{"read":true}`); code != http.StatusOK || !strings.Contains(string(body), `"read":true`) {
		t.Fatalf("read = %d %s", code, body)
	}
	var unread page
	if k.JSON(http.MethodGet, "/api/v1/notifications?unread=true", "", &unread); len(unread.Items) != 2 || unread.UnreadCount != 2 {
		t.Fatalf("unread = %+v", unread)
	}
	if code, _ := k.Do(http.MethodPost, "/api/v1/notifications/read_all", ""); code != http.StatusNoContent {
		t.Fatalf("read all = %d", code)
	}
	if code, _ := k.Do(http.MethodDelete, "/api/v1/notifications/"+p2.Items[0].ID, ""); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if code, _ := k.Do(http.MethodDelete, "/api/v1/notifications/"+p2.Items[0].ID, ""); code != http.StatusNotFound {
		t.Fatalf("delete twice = %d", code)
	}
	var after page
	if k.JSON(http.MethodGet, "/api/v1/notifications", "", &after); len(after.Items) != 2 || after.UnreadCount != 0 {
		t.Fatalf("after = %+v", after)
	}
}
