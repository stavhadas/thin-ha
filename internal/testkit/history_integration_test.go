//go:build integration

package testkit_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/testkit"
)

type historyPage struct {
	Entities []struct {
		EntityID string `json:"entity_id"`
		Points   []struct {
			T          string
			State      any
			Attributes map[string]float64
		}
	}
	NextCursor *string `json:"next_cursor"`
}

type logbookPage struct {
	Items []struct {
		T, Kind, Message string
		EntityID         string `json:"entity_id"`
		DeviceID         string `json:"device_id"`
		Data             map[string]any
	}
	NextCursor *string `json:"next_cursor"`
}

func TestHistoryAndLogbook(t *testing.T) {
	k := testkit.Start(t)
	k.Ready(1)
	from := url.QueryEscape(k.Clock.Now().Add(-time.Minute).UTC().Format("2006-01-02T15:04:05.000Z"))

	// Three commands: each one changes the light, so history has a point
	// for each and the logbook a command and a state change.
	for _, cmd := range []string{"turn_on", "turn_off", "turn_on"} {
		k.Clock.Advance(time.Second)
		if code, body := k.Do(http.MethodPost, "/api/v1/entities/"+light+"/command", `{"command":"`+cmd+`"}`); code != http.StatusAccepted {
			t.Fatalf("%s = %d %s", cmd, code, body)
		}
		k.WaitState(light, map[string]string{"turn_on": "on", "turn_off": "off"}[cmd])
	}
	var hp historyPage
	k.FlushHistory("history of the light", func() bool {
		k.JSON(http.MethodGet, "/api/v1/history?entity_ids="+light+"&from="+from, "", &hp)
		return len(hp.Entities) == 1 && len(hp.Entities[0].Points) >= 4
	})
	states := []any{}
	for _, p := range hp.Entities[0].Points {
		states = append(states, p.State)
	}
	if n := len(states); states[n-1] != "on" || states[n-2] != "off" || hp.NextCursor != nil {
		t.Fatalf("history = %+v", hp)
	}

	// Pages of 2.
	k.JSON(http.MethodGet, "/api/v1/history?entity_ids="+light+"&from="+from+"&limit=2", "", &hp)
	if len(hp.Entities[0].Points) != 2 || hp.NextCursor == nil {
		t.Fatalf("page 1 = %+v", hp)
	}
	k.JSON(http.MethodGet, "/api/v1/history?entity_ids="+light+"&from="+from+"&limit=2&cursor="+*hp.NextCursor, "", &hp)
	if len(hp.Entities[0].Points) == 0 {
		t.Fatalf("page 2 = %+v", hp)
	}

	var lp logbookPage
	k.FlushHistory("logbook", func() bool {
		k.JSON(http.MethodGet, "/api/v1/logbook?entity_id="+light, "", &lp)
		return len(lp.Items) >= 5
	})
	if lp.Items[0].Kind != "state_changed" && lp.Items[0].Kind != "command" {
		t.Fatalf("newest = %+v", lp.Items[0])
	}
	var commands int
	for _, it := range lp.Items {
		if it.Kind == "command" {
			commands++
			if src, _ := it.Data["source"].(map[string]any); src["kind"] != "user" || !strings.Contains(it.Message, "sent to") {
				t.Fatalf("command entry = %+v", it)
			}
		}
		if it.EntityID != light || it.DeviceID != bulb || it.Message == "" {
			t.Fatalf("entry = %+v", it)
		}
	}
	if commands != 3 {
		t.Fatalf("commands = %d in %+v", commands, lp.Items)
	}
	k.JSON(http.MethodGet, "/api/v1/logbook?device_id="+bulb+"&limit=1", "", &lp)
	if len(lp.Items) != 1 || lp.NextCursor == nil {
		t.Fatalf("logbook page = %+v", lp)
	}
	k.JSON(http.MethodGet, "/api/v1/logbook?device_id="+bulb+"&limit=1&cursor="+*lp.NextCursor, "", &lp)
	if len(lp.Items) != 1 {
		t.Fatalf("logbook page 2 = %+v", lp)
	}

	// An area with the light in it.
	var area struct{ ID string }
	k.JSON(http.MethodPost, "/api/v1/areas", `{"name":"Den"}`, &area)
	k.Do(http.MethodPatch, "/api/v1/entities/"+light, `{"area_id":"`+area.ID+`"}`)
	k.JSON(http.MethodGet, "/api/v1/logbook?area_id="+area.ID, "", &lp)
	if len(lp.Items) < 5 {
		t.Fatalf("area logbook = %+v", lp)
	}
	k.JSON(http.MethodGet, "/api/v1/logbook?to="+from, "", &lp)
	if len(lp.Items) != 0 {
		t.Fatalf("before from = %+v", lp)
	}

	for _, c := range []struct{ path string }{
		{"/api/v1/history?from=" + from},
		{"/api/v1/history?entity_ids=" + light},
		{"/api/v1/history?entity_ids=Bad&from=" + from},
		{"/api/v1/history?entity_ids=" + strings.Repeat(light+",", 20) + light + "&from=" + from},
		{"/api/v1/history?entity_ids=" + light + "&from=yesterday"},
		{"/api/v1/history?entity_ids=" + light + "&from=" + from + "&to=" + from},
		{"/api/v1/history?entity_ids=" + light + "&from=" + from + "&limit=0"},
		{"/api/v1/history?entity_ids=" + light + "&from=" + from + "&cursor=nope"},
		{"/api/v1/logbook?cursor=" + strings.Repeat("a", 201)},
		{"/api/v1/logbook?area_id=kitchen"},
		{"/api/v1/logbook?from=" + from + "&to=" + from},
		{"/api/v1/logbook?limit=x"},
	} {
		if code, body := k.Do(http.MethodGet, c.path, ""); code != http.StatusBadRequest || !strings.Contains(string(body), `"code":"validation_failed"`) {
			t.Errorf("%s = %d %s", c.path, code, body)
		}
	}
}
