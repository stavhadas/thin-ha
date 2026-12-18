//go:build integration

package testkit_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/stavhadas/thin-ha/internal/testkit"
)

type wsClient struct {
	t *testing.T
	c *websocket.Conn
}

func dial(t *testing.T, k *testkit.Kit) *wsClient {
	t.Helper()
	return dialAs(t, k, http.Header{"Cookie": {testkit.SessionCookie + "=" + k.Cookie}})
}

func dialAs(t *testing.T, k *testkit.Kit, header http.Header) *wsClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(k.URL, "http")+"/api/v1/ws", &websocket.DialOptions{HTTPHeader: header})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	return &wsClient{t: t, c: c}
}

func (w *wsClient) send(msg string) {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.c.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
		w.t.Fatal(err)
	}
}

func (w *wsClient) read() map[string]any {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, b, err := w.c.Read(ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		w.t.Fatal(err)
	}
	return m
}

// until reads until a message matches.
func (w *wsClient) until(cond func(map[string]any) bool) map[string]any {
	w.t.Helper()
	for {
		if m := w.read(); cond(m) {
			return m
		}
	}
}

func result(id float64) func(map[string]any) bool {
	return func(m map[string]any) bool { return m["type"] == "result" && m["id"] == id }
}

func closeCode(t *testing.T, w *wsClient) websocket.StatusCode {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		if _, _, err := w.c.Read(ctx); err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

func TestWebSocket(t *testing.T) {
	k := testkit.Start(t)
	k.Ready(1)
	k.WaitState(light, "off")
	w := dial(t, k)

	hello := w.read()
	if hello["type"] != "hello" || hello["protocol"] != 1.0 || hello["user"].(map[string]any)["role"] != "admin" {
		t.Fatalf("hello = %v", hello)
	}
	w.send(`{"id":1,"type":"ping"}`)
	if r := w.until(result(1)); r["ok"] != true {
		t.Fatalf("ping = %v", r)
	}

	// Snapshot, then events with seq from 1.
	w.send(`{"id":2,"type":"subscribe_states","filter":{"domains":["light"]}}`)
	r := w.until(result(2))
	ents := r["data"].(map[string]any)["entities"].([]any)
	if len(ents) != 1 || ents[0].(map[string]any)["state"] != "off" {
		t.Fatalf("snapshot = %v", r)
	}
	body, _ := json.Marshal(ents[0])
	if err := k.Contract().Schema("#/components/schemas/Entity", body); err != nil {
		t.Fatalf("snapshot entity: %v", err)
	}
	w.send(`{"id":3,"type":"command","entity":"` + light + `","command":"turn_on","params":{"brightness_pct":20}}`)
	if r := w.until(result(3)); r["ok"] != true || r["data"].(map[string]any)["accepted_at"] == nil {
		t.Fatalf("command = %v", r)
	}
	ev := w.until(func(m map[string]any) bool { return m["type"] == "event" && m["sub"] == 2.0 })
	e := ev["event"].(map[string]any)
	if ev["seq"] != 1.0 || e["type"] != "state_changed" || e["state"] != "on" || e["attributes"].(map[string]any)["brightness_pct"] != 20.0 {
		t.Fatalf("event = %v", ev)
	}

	// Errors keep the connection open.
	for id, c := range map[float64]struct{ msg, code string }{
		4: {`{"id":4,"type":"command","entity":"` + light + `","command":"fly"}`, "validation_failed"},
		5: {`{"id":5,"type":"command","entity":"light.nope","command":"turn_on"}`, "entity_not_found"},
		6: {`{"id":6,"type":"dance"}`, "unknown_message_type"},
		7: {`{"id":7,"type":"unsubscribe","sub":99}`, "not_found"},
		8: {`{"id":8,"type":"subscribe_states","filter":[1]}`, "validation_failed"},
		9: {`{"id":9,"type":"command","entity":"` + light + `"}`, "validation_failed"},
	} {
		w.send(c.msg)
		r := w.until(result(id))
		if r["ok"] != false || r["error"].(map[string]any)["code"] != c.code {
			t.Errorf("%s = %v; want %s", c.msg, r, c.code)
		}
	}

	// Zigbee events and pairing.
	w.send(`{"id":10,"type":"subscribe_events","topics":["zigbee","weather"]}`)
	r = w.until(result(10))
	if ig := r["data"].(map[string]any)["ignored_topics"].([]any); len(ig) != 1 || ig[0] != "weather" {
		t.Fatalf("subscribe_events = %v", r)
	}
	// The permit_join event can arrive before or after the result.
	w.send(`{"id":11,"type":"permit_join","seconds":30}`)
	var res, pj map[string]any
	for res == nil || pj == nil {
		m := w.read()
		switch {
		case result(11)(m):
			res = m
		case m["type"] == "event" && m["event"].(map[string]any)["type"] == "permit_join":
			pj = m
		}
	}
	if res["ok"] != true || res["data"].(map[string]any)["until"] == nil {
		t.Fatalf("permit_join = %v", res)
	}
	if pj["sub"] != 10.0 || pj["event"].(map[string]any)["open"] != true {
		t.Fatalf("permit event = %v", pj)
	}
	w.send(`{"id":12,"type":"permit_join","seconds":0}`)
	if r := w.until(result(12)); r["ok"] != true || r["data"].(map[string]any)["until"] != nil {
		t.Fatalf("stop = %v", r)
	}
	w.send(`{"id":13,"type":"unsubscribe","sub":10}`)
	if r := w.until(result(13)); r["ok"] != true {
		t.Fatalf("unsubscribe = %v", r)
	}
	w.send(`{"id":14,"type":"auth","token":"x"}`)
	w.until(result(14))

	// Rate limit: the 51st command in a second is refused.
	limited := false
	for i := range 55 {
		w.send(`{"id":` + itoa(100+i) + `,"type":"command","entity":"` + light + `","command":"toggle"}`)
	}
	for i := range 55 {
		r := w.until(result(float64(100 + i)))
		if r["ok"] == false && r["error"].(map[string]any)["code"] == "rate_limited" {
			limited = true
		}
	}
	if !limited {
		t.Fatal("no command was rate limited")
	}
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func TestWebSocketCloses(t *testing.T) {
	k := testkit.Start(t)
	k.Ready(1)

	// Invalid JSON: protocol error.
	w := dial(t, k)
	w.read()
	w.send(`{nope`)
	if code := closeCode(t, w); code != 4400 {
		t.Fatalf("bad JSON close = %d", code)
	}

	// No message for 60 s: keep-alive timeout.
	w = dial(t, k)
	w.read()
	k.Eventually("watchdog armed", func() bool { return k.Clock.Pending() > 0 })
	k.Clock.Advance(61 * time.Second)
	if code := closeCode(t, w); code != 4408 {
		t.Fatalf("idle close = %d", code)
	}

	// Server shutdown: a shutdown message, then 1001.
	w = dial(t, k)
	w.read()
	k.API.CloseConnections()
	if m := w.read(); m["type"] != "shutdown" {
		t.Fatalf("shutdown = %v", m)
	}
	if code := closeCode(t, w); code != websocket.StatusGoingAway {
		t.Fatalf("shutdown close = %d", code)
	}
}
