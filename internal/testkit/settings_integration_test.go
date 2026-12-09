//go:build integration

package testkit_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stavhadas/thin-ha/internal/testkit"
)

func TestSettings(t *testing.T) {
	k := testkit.Start(t)
	var st struct {
		Units  string
		Zigbee struct {
			Availability struct {
				MainsTimeoutMin int `json:"mains_timeout_min"`
				BatteryTimeoutH int `json:"battery_timeout_h"`
			}
		}
	}
	code, _, h := k.DoWith(http.MethodGet, "/api/v1/settings", "", nil)
	if code != http.StatusOK || h.Get("ETag") == "" {
		t.Fatalf("get = %d %v", code, h)
	}
	k.JSON(http.MethodGet, "/api/v1/settings", "", &st)
	if st.Units != "metric" || st.Zigbee.Availability.MainsTimeoutMin != 10 || st.Zigbee.Availability.BatteryTimeoutH != 25 {
		t.Fatalf("defaults = %+v", st)
	}
	etag := h.Get("ETag")

	// FR-05: the timeouts can be changed; Z2M is restarted with them.
	code, body, h2 := k.DoWith(http.MethodPatch, "/api/v1/settings", `{"zigbee":{"availability":{"mains_timeout_min":5}}}`,
		map[string]string{"If-Match": etag})
	if code != http.StatusOK || h2.Get("ETag") == etag {
		t.Fatalf("patch = %d %s", code, body)
	}
	if got := k.SettingsChanged(); !slices.Equal(got, []string{"zigbee"}) {
		t.Fatalf("changed = %v", got)
	}
	k.JSON(http.MethodGet, "/api/v1/settings", "", &st)
	if st.Zigbee.Availability.MainsTimeoutMin != 5 || st.Zigbee.Availability.BatteryTimeoutH != 25 {
		t.Fatalf("after patch = %+v", st)
	}

	for _, tc := range []struct {
		body, ifMatch string
		code          int
		problem       string
	}{
		{`{"zigbee":{"availability":{"mains_timeout_min":0}}}`, "", 400, "validation_failed"},
		{`{"weather":true}`, "", 400, "validation_failed"},
		{`[1]`, "", 400, "validation_failed"},
		{`{"units":"imperial"}`, etag, 412, "conflict"},
	} {
		hdr := map[string]string{}
		if tc.ifMatch != "" {
			hdr["If-Match"] = tc.ifMatch
		}
		code, body, _ := k.DoWith(http.MethodPatch, "/api/v1/settings", tc.body, hdr)
		if code != tc.code || !strings.Contains(string(body), `"code":"`+tc.problem+`"`) {
			t.Errorf("%s: %d %s", tc.body, code, body)
		}
	}
}
