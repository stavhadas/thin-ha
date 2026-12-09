package sim

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/clock"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const light = "0x00124b0000000001"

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

func newFakeBus() *fakeBus { return &fakeBus{pubc: make(chan msg, 256)} }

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

// until skips publishes until one on topic arrives.
func (b *fakeBus) until(t *testing.T, topic string) msg {
	t.Helper()
	for {
		if m := b.next(t); m.topic == BaseTopic+"/"+topic {
			return m
		}
	}
}

func (b *fakeBus) inject(topic, payload string) {
	b.mu.Lock()
	h := b.handler
	b.mu.Unlock()
	h(BaseTopic+"/"+topic, []byte(payload))
}

func (b *fakeBus) waitSubscribed() {
	for {
		b.mu.Lock()
		ok := b.handler != nil
		b.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func (b *fakeBus) last() msg {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pubs[len(b.pubs)-1]
}

func run(t *testing.T, scenario string, bus *fakeBus, clk clock.Clock) (*Sim, func() error) {
	t.Helper()
	sc, err := Load(Builtin, "scenarios/"+scenario+".json")
	if err != nil {
		t.Fatal(err)
	}
	s := New(bus, clk, sc, nil)
	ctx, cancel := context.WithCancel(t.Context())
	errc := make(chan error, 1)
	go func() { errc <- s.Run(ctx) }()
	stop := sync.OnceValue(func() error { cancel(); return <-errc })
	t.Cleanup(func() { _ = stop() })
	bus.waitSubscribed()
	return s, stop
}

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func TestAnnounceSetAndStop(t *testing.T) {
	bus := newFakeBus()
	clk := clock.NewFake(epoch)
	s, stop := run(t, "one-light", bus, clk)

	want := []struct {
		topic  string
		retain bool
	}{
		{"bridge/state", true},
		{"bridge/info", true},
		{"bridge/devices", true},
		{light + "/availability", true},
		{light, false},
	}
	var devices string
	for _, w := range want {
		m := bus.next(t)
		if m.topic != BaseTopic+"/"+w.topic || m.retain != w.retain {
			t.Fatalf("got %s retain=%v, want %s retain=%v", m.topic, m.retain, w.topic, w.retain)
		}
		if w.topic == "bridge/devices" {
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
	if len(list) != 1 || list[0].IEEE != light || list[0].FriendlyName != light || list[0].Definition.Model != "SIM-LIGHT-1" {
		t.Fatalf("bridge/devices = %+v", list)
	}

	bus.inject(light+"/set", `{"state":"ON","brightness":200,"color":"red"}`)
	if m := bus.until(t, light); m.payload != `{"brightness":200,"color_temp":370,"linkquality":120,"state":"ON"}` {
		t.Fatalf("after set: %+v", m)
	}
	bus.inject(light+"/set", `{"state":"TOGGLE"}`)
	if m := bus.until(t, light); !strings.Contains(m.payload, `"state":"OFF"`) {
		t.Fatalf("after toggle: %+v", m)
	}

	// Ignored: not JSON, unknown device, plain bridge and state topics, other base topics.
	bus.inject(light+"/set", `not json`)
	bus.inject("0x0000000000000000/set", `{"state":"ON"}`)
	bus.inject("bridge/state", `{}`)
	bus.inject(light, `{}`)
	bus.handler("other/"+light+"/set", []byte(`{"state":"OFF"}`))

	// Offline devices receive commands but do not change.
	if err := s.SetAvailable(light, false); err != nil {
		t.Fatal(err)
	}
	if m := bus.until(t, light+"/availability"); m.payload != `{"state":"offline"}` {
		t.Fatalf("availability = %+v", m)
	}
	bus.inject(light+"/set", `{"state":"ON"}`)
	waitReceived(t, s, 3)

	rec := s.Received()
	if rec[0].Device != light || !rec[0].At.Equal(clk.Now()) {
		t.Fatalf("received = %+v", rec)
	}
	if st, ok := s.State(light); !ok || st["state"] != "OFF" {
		t.Fatalf("state = %v %v", st, ok)
	}
	if _, ok := s.State("nobody"); ok {
		t.Fatal("unknown device has state")
	}

	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if m := bus.last(); m.topic != BaseTopic+"/bridge/state" || m.payload != `{"state":"offline"}` || !m.retain {
		t.Fatalf("last publish = %+v", m)
	}
}

func waitReceived(t *testing.T, s *Sim, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(s.Received()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("received %d, want %d", len(s.Received()), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestReportLeaveAndBridge(t *testing.T) {
	bus := newFakeBus()
	s, _ := run(t, "one-light", bus, clock.NewFake(epoch))
	bus.drain()
	if err := s.Report(light, map[string]any{"brightness": 3}); err != nil {
		t.Fatal(err)
	}
	if m := bus.until(t, light); !strings.Contains(m.payload, `"brightness":3`) {
		t.Fatalf("report = %+v", m)
	}
	if err := s.SetBridgeOnline(false); err != nil {
		t.Fatal(err)
	}
	if m := bus.until(t, "bridge/state"); m.payload != `{"state":"offline"}` {
		t.Fatalf("bridge = %+v", m)
	}
	if err := s.Leave(light); err != nil {
		t.Fatal(err)
	}
	if m := bus.until(t, "bridge/event"); !strings.Contains(m.payload, `"device_leave"`) {
		t.Fatalf("event = %+v", m)
	}
	if m := bus.until(t, "bridge/devices"); m.payload != `[]` {
		t.Fatalf("devices = %+v", m)
	}
	for _, err := range []error{s.Report("x", nil), s.SetAvailable("x", true), s.Leave(light)} {
		if err == nil {
			t.Fatal("unknown device accepted")
		}
	}
}

func TestPermitJoinAndJoins(t *testing.T) {
	bus := newFakeBus()
	clk := clock.NewFake(epoch)
	s, _ := run(t, "rig-like", bus, clk)
	bus.drain()
	const (
		joinOK     = "0xa4c1380000000011"
		joinUnsupp = "0xa4c1380000000012"
		joinFail   = "0xa4c1380000000013"
	)

	bus.inject("bridge/request/permit_join", `{"time":60,"transaction":"t1"}`)
	if m := bus.until(t, "bridge/info"); !strings.Contains(m.payload, `"permit_join":true`) ||
		!strings.Contains(m.payload, `"permit_join_end"`) {
		t.Fatalf("info = %+v", m)
	}
	if m := bus.until(t, "bridge/response/permit_join"); m.payload != `{"data":{"time":60},"status":"ok","transaction":"t1"}` {
		t.Fatalf("response = %+v", m)
	}
	if open, until := s.PermitJoin(); !open || !until.Equal(epoch.Add(time.Minute)) {
		t.Fatalf("permit = %v %v", open, until)
	}

	// First join at 10 s: joined, interview started, then successful.
	clk.Advance(10 * time.Second)
	if m := bus.until(t, "bridge/event"); !strings.Contains(m.payload, `"device_joined"`) || !strings.Contains(m.payload, joinOK) {
		t.Fatalf("joined = %+v", m)
	}
	if m := bus.until(t, "bridge/event"); !strings.Contains(m.payload, `"status":"started"`) {
		t.Fatalf("interview = %+v", m)
	}
	if m := bus.until(t, "bridge/devices"); !strings.Contains(m.payload, `"interview_state":"IN_PROGRESS"`) {
		t.Fatalf("devices = %+v", m)
	}
	clk.Advance(InterviewTime)
	if m := bus.until(t, "bridge/event"); !strings.Contains(m.payload, `"status":"successful"`) ||
		!strings.Contains(m.payload, `"supported":true`) || !strings.Contains(m.payload, `"definition"`) {
		t.Fatalf("interview = %+v", m)
	}
	bus.until(t, "bridge/devices")
	if m := bus.until(t, joinOK+"/availability"); m.payload != `{"state":"online"}` {
		t.Fatalf("availability = %+v", m)
	}
	bus.until(t, joinOK)

	// Second join (20 s): unsupported.
	clk.Advance(8 * time.Second)
	bus.until(t, "bridge/event")
	bus.until(t, "bridge/event")
	clk.Advance(InterviewTime)
	if m := bus.until(t, "bridge/event"); !strings.Contains(m.payload, `"supported":false`) || !strings.Contains(m.payload, joinUnsupp) {
		t.Fatalf("unsupported = %+v", m)
	}
	if m := bus.until(t, "bridge/devices"); !strings.Contains(m.payload, `"supported":false`) {
		t.Fatalf("devices = %+v", m)
	}

	// Third join (30 s): the interview fails.
	clk.Advance(8 * time.Second)
	bus.until(t, "bridge/event")
	bus.until(t, "bridge/event")
	clk.Advance(InterviewTime)
	if m := bus.until(t, "bridge/event"); !strings.Contains(m.payload, `"status":"failed"`) || !strings.Contains(m.payload, joinFail) {
		t.Fatalf("failed = %+v", m)
	}
	if m := bus.until(t, "bridge/devices"); !strings.Contains(m.payload, `"interview_state":"FAILED"`) {
		t.Fatalf("devices = %+v", m)
	}

	// Permit-join closes on its own at 60 s.
	clk.Advance(30 * time.Second)
	if m := bus.until(t, "bridge/info"); !strings.Contains(m.payload, `"permit_join":false`) {
		t.Fatalf("info = %+v", m)
	}
	if open, _ := s.PermitJoin(); open {
		t.Fatal("still open")
	}
}

func TestPermitJoinStopAndErrors(t *testing.T) {
	bus := newFakeBus()
	clk := clock.NewFake(epoch)
	s, _ := run(t, "pairing-demo", bus, clk)
	bus.drain()

	bus.inject("bridge/request/permit_join", `{"value":true}`)
	if m := bus.until(t, "bridge/response/permit_join"); m.payload != `{"data":{"time":254},"status":"ok"}` {
		t.Fatalf("response = %+v", m)
	}
	bus.inject("bridge/request/permit_join", `{"time":0,"transaction":2}`)
	if m := bus.until(t, "bridge/info"); !strings.Contains(m.payload, `"permit_join":false`) {
		t.Fatalf("info = %+v", m)
	}
	bus.until(t, "bridge/response/permit_join")
	// The pending join was cancelled with the close.
	clk.Advance(time.Minute)
	if _, ok := s.State("0xa4c1380000000011"); ok {
		t.Fatal("device joined while closed")
	}

	for payload, want := range map[string]string{
		`{"time":300}`: `time must be 0-254`,
		`nope`:         `invalid JSON`,
	} {
		bus.inject("bridge/request/permit_join", payload)
		if m := bus.until(t, "bridge/response/permit_join"); !strings.Contains(m.payload, want) {
			t.Fatalf("%s: response = %+v", payload, m)
		}
	}
	bus.inject("bridge/request/backup", `{}`)
	if m := bus.until(t, "bridge/response/backup"); !strings.Contains(m.payload, `unsupported request`) {
		t.Fatalf("backup = %+v", m)
	}
}

func TestQueueFullDrops(t *testing.T) {
	sc, err := Load(Builtin, "scenarios/one-light.json")
	if err != nil {
		t.Fatal(err)
	}
	s := New(newFakeBus(), clock.Real{}, sc, nil)
	for range queueSize + 5 {
		s.onMessage(BaseTopic+"/"+light+"/set", []byte(`{}`))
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
	for _, topic := range []string{"bridge/state", "bridge/info", "bridge/devices", light + "/availability", light} {
		bus := newFakeBus()
		bus.failPub = BaseTopic + "/" + topic
		if err := New(bus, clock.Real{}, sc, nil).Run(t.Context()); err == nil {
			t.Errorf("%s: want an error", topic)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	lightFixture, err := Builtin.ReadFile("fixtures/generic-light.json")
	if err != nil {
		t.Fatal(err)
	}
	dev := func(ieee string) string {
		return `{"fixture":"generic-light","ieee":"` + ieee + `"}`
	}
	cases := map[string]string{
		"syntax":         `{`,
		"type":           `{"devices": 3}`,
		"no devices":     `{"devices": []}`,
		"bad ieee":       `{"devices": [` + dev("0x12") + `]}`,
		"duplicate":      `{"devices": [` + dev(light) + `,` + dev(light) + `]}`,
		"join duplicate": `{"devices": [` + dev(light) + `], "joins": [{"fixture":"generic-light","ieee":"` + light + `","after":"1s"}]}`,
		"bad interview":  `{"joins": [{"fixture":"generic-light","ieee":"` + light + `","after":"1s","interview":"maybe"}]}`,
		"bad after":      `{"joins": [{"fixture":"generic-light","ieee":"` + light + `","after":"soon"}]}`,
		"after type":     `{"joins": [{"fixture":"generic-light","ieee":"` + light + `","after":3}]}`,
		"no fixture":     `{"devices": [{"fixture":"missing","ieee":"` + light + `"}]}`,
		"bad fixture":    `{"devices": [{"fixture":"empty","ieee":"` + light + `"}]}`,
		"bad every":      `{"devices": [{"fixture":"generic-light","ieee":"` + light + `","report":{"every":"0s"}}]}`,
		"bad walk":       `{"devices": [{"fixture":"generic-light","ieee":"` + light + `","report":{"every":"1s","walk":{"brightness":{"min":1,"max":1,"step":1}}}}]}`,
		"bad cycle":      `{"devices": [{"fixture":"generic-light","ieee":"` + light + `","report":{"every":"1s","cycle":{"state":{"values":["ON"],"chance":1}}}}]}`,
		"bad flap":       `{"devices": [{"fixture":"generic-light","ieee":"` + light + `","flap":{"every":"1m","down":"1m"}}]}`,
	}
	for name, body := range cases {
		fsys := fstest.MapFS{
			"scenarios/s.json":            {Data: []byte(body)},
			"fixtures/generic-light.json": {Data: lightFixture},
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

func TestLoadBuiltins(t *testing.T) {
	for _, name := range []string{"one-light", "pairing-demo", "rig-like", "flapping", "home-50", "load-150", "interview-fail"} {
		sc, err := LoadFile("scenarios/" + name + ".json")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if sc.Name != name {
			t.Fatalf("%s: name %q", name, sc.Name)
		}
	}
}

// drain drops the publishes seen so far (the announcement).
func (b *fakeBus) drain() {
	for {
		select {
		case <-b.pubc:
		default:
			return
		}
	}
}
