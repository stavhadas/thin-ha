package z2m

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/sim"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// memBus is an in-memory MQTT stand-in: retained messages, "#" filters,
// synchronous delivery like the broker's inline client.
type memBus struct {
	mu       sync.Mutex
	subs     map[int]sub
	retained []message
	failPub  bool
}

type sub struct {
	prefix string
	h      func(string, []byte)
}

func newMemBus() *memBus { return &memBus{subs: map[int]sub{}} }

func (b *memBus) Publish(topic string, payload []byte, retain bool) error {
	b.mu.Lock()
	if b.failPub {
		b.mu.Unlock()
		return errors.New("broker closed")
	}
	if retain {
		for i, m := range b.retained {
			if m.topic == topic {
				b.retained = append(b.retained[:i], b.retained[i+1:]...)
				break
			}
		}
		b.retained = append(b.retained, message{topic, payload})
	}
	var hs []func(string, []byte)
	for _, s := range b.subs {
		if strings.HasPrefix(topic, s.prefix) {
			hs = append(hs, s.h)
		}
	}
	b.mu.Unlock()
	for _, h := range hs {
		h(topic, payload)
	}
	return nil
}

func (b *memBus) Subscribe(filter string, id int, h func(string, []byte)) error {
	prefix := strings.TrimSuffix(filter, "#")
	b.mu.Lock()
	b.subs[id] = sub{prefix, h}
	var ret []message
	for _, m := range b.retained {
		if strings.HasPrefix(m.topic, prefix) {
			ret = append(ret, m)
		}
	}
	b.mu.Unlock()
	for _, m := range ret {
		h(m.topic, m.payload)
	}
	return nil
}

func (b *memBus) Unsubscribe(_ string, id int) error {
	b.mu.Lock()
	delete(b.subs, id)
	b.mu.Unlock()
	return nil
}

type rig struct {
	bus *memBus
	clk *clock.Fake
	sim *sim.Sim
	a   *Adapter
}

var epoch = time.Date(2027, 4, 2, 19, 0, 0, 0, time.UTC)

func start(t *testing.T, scenario string) *rig {
	t.Helper()
	r := &rig{bus: newMemBus(), clk: clock.NewFake(epoch)}
	sc, err := sim.Load(sim.Builtin, "scenarios/"+scenario+".json")
	if err != nil {
		t.Fatal(err)
	}
	r.sim = sim.New(r.bus, r.clk, sc, nil)
	r.a = New(Options{Bus: r.bus, Clock: r.clk, Port: "/dev/ttyUSB0", RequestTimeout: time.Second})
	if s := r.a.Status(); s.State != adapter.StatusStarting || s.Coordinator.Port != "/dev/ttyUSB0" || r.a.Name() != "zigbee" {
		t.Fatalf("initial status = %+v", s)
	}

	ctx, cancel := context.WithCancel(context.Background())
	simDone, aDone := make(chan error, 1), make(chan error, 1)
	go func() { simDone <- r.sim.Run(ctx) }()
	n := 3 + len(sc.Devices)                                   // bridge state, info, devices + one availability each
	r.wait(t, func() bool { return len(r.bus.retained) >= n }) // announce done before the adapter subscribes
	go func() { aDone <- r.a.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-simDone; err != nil {
			t.Error(err)
		}
		if err := <-aDone; err != nil {
			t.Error(err)
		}
	})
	return r
}

func (r *rig) wait(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		r.bus.mu.Lock()
		ok := cond()
		r.bus.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(time.Millisecond)
	}
}

// next returns the next event of kind, skipping others.
func (r *rig) next(t *testing.T, kind string) adapter.Event {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case ev, ok := <-r.a.Events():
			if !ok {
				t.Fatal("events closed")
			}
			if ev.Kind == kind {
				return ev
			}
		case <-timeout:
			t.Fatalf("no %s event", kind)
		}
	}
}

func (r *rig) ready(t *testing.T) {
	t.Helper()
	for r.a.Status().State != adapter.StatusReady {
		r.next(t, adapter.EventStatus)
	}
}

func TestReadSide(t *testing.T) {
	r := start(t, "rig-like")
	r.ready(t)
	r.next(t, adapter.EventDevices)
	for len(r.a.Devices()) == 0 {
		r.next(t, adapter.EventDevices)
	}

	s := r.a.Status()
	if s.Coordinator.Family != "ezsp" || s.PermitJoin {
		t.Fatalf("status = %+v", s)
	}
	devs := r.a.Devices()
	if len(devs) != 7 {
		t.Fatalf("devices = %d", len(devs))
	}
	ts12 := devs[2]
	if ts12.ID != "0xa4c1380000000003" || ts12.Manufacturer != "Tuya" || ts12.Model != "TS0012" || ts12.Firmware != "1.1.0" ||
		ts12.PowerSource != adapter.PowerBattery || !ts12.Supported || ts12.Interview != adapter.InterviewSuccessful || len(ts12.Capabilities) != 3 {
		t.Fatalf("ts0012 = %+v", ts12)
	}

	// A report becomes entity values; availability becomes an event.
	if err := r.sim.Report("0x00158d0000000001", map[string]any{"contact": false}); err != nil {
		t.Fatal(err)
	}
	ev := r.next(t, adapter.EventState)
	for ev.DeviceID != "0x00158d0000000001" || ev.Values[0].State != "on" {
		ev = r.next(t, adapter.EventState)
	}
	// The report carries the device's whole state: contact, battery and signal.
	if len(ev.Values) != 3 || ev.Values[0].Key != "contact" || ev.Values[0].State != "on" || ev.Values[1].State != 97.0 {
		t.Fatalf("state = %+v", ev)
	}
	if err := r.sim.SetAvailable("0x00158d0000000001", false); err != nil {
		t.Fatal(err)
	}
	ev = r.next(t, adapter.EventAvailability)
	for ev.DeviceID != "0x00158d0000000001" {
		ev = r.next(t, adapter.EventAvailability)
	}
	if ev.Available {
		t.Fatalf("availability = %+v", ev)
	}

	// The bridge going offline makes the adapter down; the supervisor can override.
	if err := r.sim.SetBridgeOnline(false); err != nil {
		t.Fatal(err)
	}
	r.next(t, adapter.EventStatus)
	if s := r.a.Status(); s.State != adapter.StatusDown || s.Reason != ReasonBridgeOffline {
		t.Fatalf("status = %+v", s)
	}
	const port = "/dev/serial/by-id/usb-dongle"
	r.a.SetProcessStatus(&adapter.Status{State: adapter.StatusDegraded, Reason: "firmware_too_old", Coordinator: adapter.Coordinator{Port: port}})
	r.next(t, adapter.EventStatus)
	if s := r.a.Status(); s.State != adapter.StatusDegraded || s.Coordinator.Family != "ezsp" || s.Coordinator.Port != port {
		t.Fatalf("override = %+v", s)
	}
	r.a.SetProcessStatus(nil)
	r.next(t, adapter.EventStatus)
	if s := r.a.Status(); s.Coordinator.Port != port {
		t.Fatalf("the detected port was lost: %+v", s)
	}
	if err := r.a.Command(context.Background(), adapter.Command{DeviceID: ts12.ID, Key: "switch_left", Name: "turn_on"}); !errors.Is(err, adapter.ErrUnavailable) {
		t.Fatalf("command while down = %v", err)
	}
	if err := r.a.PermitJoin(context.Background(), 10); !errors.Is(err, adapter.ErrUnavailable) {
		t.Fatalf("permit while down = %v", err)
	}
}

func TestCommandsAndPairing(t *testing.T) {
	r := start(t, "rig-like")
	r.ready(t)
	for len(r.a.Devices()) == 0 {
		r.next(t, adapter.EventDevices)
	}
	ctx := context.Background()

	const ts12 = "0xa4c1380000000003"
	if err := r.a.Command(ctx, adapter.Command{DeviceID: ts12, Key: "switch_left", Name: "toggle"}); err != nil {
		t.Fatal(err)
	}
	ev := r.next(t, adapter.EventState)
	for ev.DeviceID != ts12 || ev.Values[0].State != "on" {
		ev = r.next(t, adapter.EventState)
	}
	if ev.Values[0].State != "on" || ev.Values[1].State != "on" {
		t.Fatalf("after toggle = %+v", ev.Values)
	}
	for _, c := range []struct {
		cmd  adapter.Command
		want error
	}{
		{adapter.Command{DeviceID: "0x0000000000000009", Key: "switch", Name: "turn_on"}, adapter.ErrUnknownDevice},
		{adapter.Command{DeviceID: ts12, Key: "nope", Name: "turn_on"}, adapter.ErrUnknownDevice},
		{adapter.Command{DeviceID: ts12, Key: "switch_left", Name: "open"}, adapter.ErrNotSupported},
	} {
		if err := r.a.Command(ctx, c.cmd); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v, want %v", c.cmd, err, c.want)
		}
	}

	// Permit-join: answered with the transaction, reflected in Status.
	if err := r.a.PermitJoin(ctx, 60); err != nil {
		t.Fatal(err)
	}
	for !r.a.Status().PermitJoin {
		r.next(t, adapter.EventStatus)
	}
	if s := r.a.Status(); !s.PermitJoinUntil.Equal(epoch.Add(time.Minute)) {
		t.Fatalf("until = %v", s.PermitJoinUntil)
	}
	r.clk.Advance(10 * time.Second)
	if ev := r.next(t, adapter.EventJoined); ev.DeviceID != "0xa4c1380000000011" {
		t.Fatalf("joined = %+v", ev)
	}
	if ev := r.next(t, adapter.EventInterview); ev.Interview != adapter.InterviewPending {
		t.Fatalf("interview = %+v", ev)
	}
	r.clk.Advance(sim.InterviewTime)
	if ev := r.next(t, adapter.EventInterview); ev.Interview != adapter.InterviewSuccessful || !ev.Supported {
		t.Fatalf("interview = %+v", ev)
	}
	// Unsupported, then failed.
	r.clk.Advance(8 * time.Second)
	r.next(t, adapter.EventJoined)
	r.clk.Advance(sim.InterviewTime)
	r.next(t, adapter.EventInterview)
	if ev := r.next(t, adapter.EventInterview); ev.Supported {
		t.Fatalf("unsupported = %+v", ev)
	}
	r.next(t, adapter.EventDevices)
	for _, d := range r.a.Devices() {
		if d.ID == "0xa4c1380000000012" && (d.Supported || len(d.Capabilities) != 0) {
			t.Fatalf("unsupported device = %+v", d)
		}
	}
	r.clk.Advance(8 * time.Second)
	r.next(t, adapter.EventJoined)
	r.clk.Advance(sim.InterviewTime)
	r.next(t, adapter.EventInterview)
	if ev := r.next(t, adapter.EventInterview); ev.Interview != adapter.InterviewFailed {
		t.Fatalf("failed = %+v", ev)
	}

	if err := r.a.PermitJoin(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := r.a.PermitJoin(ctx, 300); err == nil {
		t.Fatal("300 s accepted")
	}

	// A leave is an event.
	if err := r.sim.Leave(ts12); err != nil {
		t.Fatal(err)
	}
	if ev := r.next(t, adapter.EventLeft); ev.DeviceID != ts12 {
		t.Fatalf("left = %+v", ev)
	}
}

func TestRequestTimeoutAndErrors(t *testing.T) {
	r := start(t, "one-light")
	r.ready(t)
	ctx := context.Background()

	errc := make(chan error, 1)

	r.bus.mu.Lock()
	delete(r.bus.subs, 0x5157) // the sim's subscription: requests go unanswered
	r.bus.mu.Unlock()
	go func() { errc <- r.a.PermitJoin(ctx, 10) }()
	if err := r.advanceUntil(t, errc); !errors.Is(err, adapter.ErrTimeout) {
		t.Fatalf("timeout = %v", err)
	}

	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := r.a.PermitJoin(cctx, 10); !errors.Is(err, adapter.ErrTimeout) {
		t.Fatalf("cancelled = %v", err)
	}

	// An error answer.
	go func() { errc <- r.a.PermitJoin(ctx, 10) }()
	for r.pendingTxn() == "" {
		time.Sleep(time.Millisecond)
	}
	resp, _ := json.Marshal(map[string]any{"status": "error", "error": "busy", "transaction": r.pendingTxn()})
	if err := r.bus.Publish(DefaultBaseTopic+"/bridge/response/permit_join", resp, false); err != nil {
		t.Fatal(err)
	}
	if err := <-errc; err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("error answer = %v", err)
	}

	// A broken broker makes publishes fail.
	r.bus.mu.Lock()
	r.bus.failPub = true
	r.bus.mu.Unlock()
	if err := r.a.Command(ctx, adapter.Command{DeviceID: "0x00124b0000000001", Key: "light", Name: "turn_on"}); !errors.Is(err, adapter.ErrUnavailable) {
		t.Fatalf("publish failure = %v", err)
	}
	if err := r.a.PermitJoin(ctx, 10); !errors.Is(err, adapter.ErrUnavailable) {
		t.Fatalf("publish failure = %v", err)
	}
	r.bus.mu.Lock()
	r.bus.failPub = false
	r.bus.mu.Unlock()
}

func (r *rig) pendingTxn() string {
	r.a.mu.Lock()
	defer r.a.mu.Unlock()
	for id := range r.a.pending {
		return id
	}
	return ""
}

func TestBadMessagesAreIgnored(t *testing.T) {
	r := start(t, "one-light")
	r.ready(t)
	for topic, payload := range map[string]string{
		"bridge/state":                    `{"state":"maybe"}`,
		"bridge/info":                     `[`,
		"bridge/devices":                  `{}`,
		"bridge/event":                    `{"type":"device_interview","data":{"ieee_address":"0x1","status":"odd"}}`,
		"bridge/logging":                  `{}`,
		"bridge/response/permit_join":     `{"status":"ok","transaction":"unknown"}`,
		"0x00124b0000000001/availability": `{"state":"?"}`,
		"0x00124b0000000001":              `nope`,
		"0x0000000000000009":              `{"state":"ON"}`,
	} {
		if err := r.bus.Publish(DefaultBaseTopic+"/"+topic, []byte(payload), false); err != nil {
			t.Fatal(err)
		}
	}
	_ = r.bus.Publish("elsewhere/x", []byte(`{}`), false)
	r.a.onMessage("x", nil)
	if s := r.a.Status(); s.State != adapter.StatusReady {
		t.Fatalf("status = %+v", s)
	}
	// Legacy plain-string bridge state.
	if err := r.bus.Publish(DefaultBaseTopic+"/bridge/state", []byte("offline"), true); err != nil {
		t.Fatal(err)
	}
	for r.a.Status().State != adapter.StatusDown {
		r.next(t, adapter.EventStatus)
	}

	// A restarted Z2M: "starting" until the bridge is online again.
	r.a.SetProcessStatus(&adapter.Status{State: adapter.StatusStarting, Reason: "z2m_starting"})
	if err := r.bus.Publish(DefaultBaseTopic+"/bridge/state", []byte(`{"state":"online"}`), true); err != nil {
		t.Fatal(err)
	}
	for r.a.Status().State != adapter.StatusReady {
		r.next(t, adapter.EventStatus)
	}
}

func TestEmitAfterCloseAndOverflow(t *testing.T) {
	a := New(Options{Bus: newMemBus(), Clock: clock.NewFake(epoch)})
	for range eventsSize + 3 {
		a.emit(adapter.Event{Kind: adapter.EventDevices})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.Run(ctx); err != nil {
		t.Fatal(err)
	}
	a.SetProcessStatus(&adapter.Status{State: adapter.StatusDown}) // no panic after close
	for range inboxSize + 3 {
		a.onMessage("thinha/z2m/x", nil)
	}
}

// advanceUntil moves the fake clock until errc yields.
func (r *rig) advanceUntil(t *testing.T, errc <-chan error) error {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-errc:
			return err
		default:
			r.clk.Advance(100 * time.Millisecond)
			time.Sleep(time.Millisecond)
		}
	}
	t.Fatal("no result")
	return nil
}
