package sim

import (
	"strings"
	"testing"

	"github.com/stavhadas/thin-ha/internal/clock"
)

func TestRemoveAndRejoin(t *testing.T) {
	bus := newFakeBus()
	clk := clock.NewFake(epoch)
	s, _ := run(t, "one-light", bus, clk)
	bus.drain()

	// Unknown device, then an offline one without force: errors.
	bus.inject("bridge/request/device/remove", `{"id":"0x00124b00000000ff","transaction":"t1"}`)
	if m := bus.until(t, "bridge/response/device/remove"); !strings.Contains(m.payload, `"status":"error"`) || !strings.Contains(m.payload, "does not exist") {
		t.Fatalf("unknown = %+v", m)
	}
	if err := s.SetAvailable(light, false); err != nil {
		t.Fatal(err)
	}
	bus.inject("bridge/request/device/remove", `{"id":"`+light+`","transaction":"t2"}`)
	if m := bus.until(t, "bridge/response/device/remove"); !strings.Contains(m.payload, "timeout") || !strings.Contains(m.payload, `"transaction":"t2"`) {
		t.Fatalf("offline = %+v", m)
	}

	// With force it goes, and the device list no longer has it.
	bus.inject("bridge/request/device/remove", `{"id":"`+light+`","force":true,"transaction":"t3"}`)
	if m := bus.until(t, "bridge/devices"); strings.Contains(m.payload, light) {
		t.Fatalf("devices = %+v", m)
	}
	if m := bus.until(t, "bridge/response/device/remove"); !strings.Contains(m.payload, `"status":"ok"`) || !strings.Contains(m.payload, `"force":true`) {
		t.Fatalf("removed = %+v", m)
	}
	if _, ok := s.State(light); ok {
		t.Fatal("state still known")
	}

	// Pairing again brings it back.
	bus.inject("bridge/request/permit_join", `{"time":60}`)
	bus.until(t, "bridge/response/permit_join")
	clk.Advance(InterviewTime)
	if m := bus.until(t, "bridge/event"); !strings.Contains(m.payload, `"device_joined"`) || !strings.Contains(m.payload, light) {
		t.Fatalf("joined = %+v", m)
	}
	bus.until(t, "bridge/event") // interview started
	clk.Advance(InterviewTime)
	if m := bus.until(t, "bridge/event"); !strings.Contains(m.payload, `"status":"successful"`) {
		t.Fatalf("interview = %+v", m)
	}
	if _, ok := s.State(light); !ok {
		t.Fatal("not back")
	}
	// It joins only once: the queue is empty again.
	s.mu.Lock()
	n := len(s.rejoins)
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("rejoins left = %d", n)
	}
}
