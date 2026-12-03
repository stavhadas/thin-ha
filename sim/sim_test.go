package sim

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/clock"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type msg struct {
	topic   string
	payload string
	retain  bool
}

// fakeBus records publishes and lets the test inject messages.
type fakeBus struct {
	mu      sync.Mutex
	pubs    []msg
	handler func(string, []byte)
	failPub string
	pubc    chan msg
}

func newFakeBus() *fakeBus { return &fakeBus{pubc: make(chan msg, 64)} }

func (b *fakeBus) Publish(topic string, payload []byte, retain bool) error {
	if topic == b.failPub {
		return errors.New("publish failed")
	}
	m := msg{topic, string(payload), retain}
	b.mu.Lock()
	b.pubs = append(b.pubs, m)
	h := b.handler
	b.mu.Unlock()
	b.pubc <- m
	if h != nil {
		h(topic, payload)
	}
	return nil
}

func (b *fakeBus) Subscribe(filter string, _ int, h func(string, []byte)) error {
	if filter != BaseTopic+"/#" {
		return errors.New("unexpected filter " + filter)
	}
	b.mu.Lock()
	b.handler = h
	b.mu.Unlock()
	return nil
}

func (b *fakeBus) Unsubscribe(string, int) error {
	b.mu.Lock()
	b.handler = nil
	b.mu.Unlock()
	return nil
}

func (b *fakeBus) next(t *testing.T) msg {
	t.Helper()
	select {
	case m := <-b.pubc:
		return m
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a publish")
		return msg{}
	}
}

func run(t *testing.T, bus *fakeBus, clk clock.Clock) (*Sim, func() error) {
	t.Helper()
	sc, err := Load(Builtin, "scenarios/one-light.json")
	if err != nil {
		t.Fatal(err)
	}
	s := New(bus, clk, sc, nil)
	ctx, cancel := context.WithCancel(t.Context())
	errc := make(chan error, 1)
	go func() { errc <- s.Run(ctx) }()
	stop := sync.OnceValue(func() error { cancel(); return <-errc })
	t.Cleanup(func() { _ = stop() })
	return s, stop
}

func TestAnnounceSetAndStop(t *testing.T) {
	bus := newFakeBus()
	clk := clock.NewFake(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	s, stop := run(t, bus, clk)

	want := []struct {
		topic  string
		retain bool
	}{
		{"zigbee2mqtt/bridge/state", true},
		{"zigbee2mqtt/bridge/info", true},
		{"zigbee2mqtt/bridge/devices", true},
		{"zigbee2mqtt/kitchen_light", false},
	}
	var devices string
	for _, w := range want {
		m := bus.next(t)
		if m.topic != w.topic || m.retain != w.retain {
			t.Fatalf("got %s retain=%v, want %s retain=%v", m.topic, m.retain, w.topic, w.retain)
		}
		if w.topic == "zigbee2mqtt/bridge/devices" {
			devices = m.payload
		}
	}

	var list []struct {
		IEEE         string `json:"ieee_address"`
		FriendlyName string `json:"friendly_name"`
		Definition   struct {
			Model string `json:"model"`
		} `json:"definition"`
	}
	if err := json.Unmarshal([]byte(devices), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].IEEE != "0x00124b0000000001" || list[0].FriendlyName != "kitchen_light" || list[0].Definition.Model != "SIM-LIGHT-1" {
		t.Fatalf("bridge/devices = %+v", list)
	}

	// Wait until the sim is subscribed, then send commands by name and by ieee.
	for bus.handlerNil() {
		time.Sleep(time.Millisecond)
	}
	bus.inject("zigbee2mqtt/kitchen_light/set", `{"state":"ON","brightness":200,"color":"red"}`)
	if m := bus.next(t); m.topic != "zigbee2mqtt/kitchen_light" || m.payload != `{"brightness":200,"linkquality":120,"state":"ON"}` {
		t.Fatalf("after set: %+v", m)
	}
	bus.inject("zigbee2mqtt/0x00124b0000000001/set", `{"state":"TOGGLE"}`)
	if m := bus.next(t); m.payload != `{"brightness":200,"linkquality":120,"state":"OFF"}` {
		t.Fatalf("after toggle: %+v", m)
	}
	bus.inject("zigbee2mqtt/kitchen_light/set", `{"state":"TOGGLE"}`)
	if m := bus.next(t); m.payload != `{"brightness":200,"linkquality":120,"state":"ON"}` {
		t.Fatalf("after second toggle: %+v", m)
	}

	// Ignored: not JSON, unknown device, bridge requests, plain state topics.
	bus.inject("zigbee2mqtt/kitchen_light/set", `not json`)
	bus.inject("zigbee2mqtt/nobody/set", `{"state":"ON"}`)
	bus.inject("zigbee2mqtt/bridge/request/permit_join/set", `{}`)
	bus.inject("other/kitchen_light/set", `{"state":"OFF"}`)

	rec := s.Received()
	if len(rec) != 3 || rec[0].Device != "kitchen_light" || !rec[0].At.Equal(clk.Now()) {
		t.Fatalf("received = %+v", rec)
	}
	if st, ok := s.State("0x00124b0000000001"); !ok || st["state"] != "ON" {
		t.Fatalf("state = %v %v", st, ok)
	}
	if _, ok := s.State("nobody"); ok {
		t.Fatal("unknown device has state")
	}

	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if m := bus.last(); m.topic != "zigbee2mqtt/bridge/state" || m.payload != `{"state":"offline"}` || !m.retain {
		t.Fatalf("last publish = %+v", m)
	}
}

func TestQueueFullDrops(t *testing.T) {
	sc, err := Load(Builtin, "scenarios/one-light.json")
	if err != nil {
		t.Fatal(err)
	}
	s := New(newFakeBus(), clock.Real{}, sc, nil)
	for range queueSize + 5 {
		s.onMessage("zigbee2mqtt/kitchen_light/set", []byte(`{}`))
	}
	if len(s.queue) != queueSize {
		t.Fatalf("queue len %d", len(s.queue))
	}
}

func TestRunPublishFailure(t *testing.T) {
	sc, err := Load(Builtin, "scenarios/one-light.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, topic := range []string{"zigbee2mqtt/bridge/state", "zigbee2mqtt/bridge/info", "zigbee2mqtt/bridge/devices", "zigbee2mqtt/kitchen_light"} {
		bus := newFakeBus()
		bus.failPub = topic
		if err := New(bus, clock.Real{}, sc, nil).Run(t.Context()); err == nil {
			t.Errorf("%s: want an error", topic)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	light, err := Builtin.ReadFile("fixtures/generic-light.json")
	if err != nil {
		t.Fatal(err)
	}
	dev := func(ieee, name string) string {
		return `{"fixture":"generic-light","ieee":"` + ieee + `","friendly_name":"` + name + `"}`
	}
	cases := map[string]string{
		"syntax":      `{`,
		"type":        `{"devices": 3}`,
		"no devices":  `{"devices": []}`,
		"bad ieee":    `{"devices": [` + dev("0x12", "a") + `]}`,
		"no name":     `{"devices": [` + dev("0x00124b0000000001", "") + `]}`,
		"duplicate":   `{"devices": [` + dev("0x00124b0000000001", "a") + `,` + dev("0x00124b0000000001", "b") + `]}`,
		"no fixture":  `{"devices": [{"fixture":"missing","ieee":"0x00124b0000000001","friendly_name":"a"}]}`,
		"bad fixture": `{"devices": [{"fixture":"empty","ieee":"0x00124b0000000001","friendly_name":"a"}]}`,
	}
	for name, body := range cases {
		fsys := fstest.MapFS{
			"scenarios/s.json":            {Data: []byte(body)},
			"fixtures/generic-light.json": {Data: light},
			"fixtures/empty.json":         {Data: []byte(`{"synthetic":true}`)},
		}
		if _, err := Load(fsys, "scenarios/s.json"); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := Load(fstest.MapFS{}, "scenarios/none.json"); err == nil {
		t.Error("missing scenario: want an error")
	}
}

func TestLoadFile(t *testing.T) {
	sc, err := LoadFile("scenarios/one-light.json")
	if err != nil {
		t.Fatal(err)
	}
	if sc.Name != "one-light" || len(sc.Devices) != 1 || !sc.fixtures["generic-light"].Synthetic {
		t.Fatalf("scenario = %+v", sc)
	}
}

func (b *fakeBus) inject(topic, payload string) {
	b.mu.Lock()
	h := b.handler
	b.mu.Unlock()
	h(topic, []byte(payload))
}

func (b *fakeBus) handlerNil() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.handler == nil
}

func (b *fakeBus) last() msg {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pubs[len(b.pubs)-1]
}
