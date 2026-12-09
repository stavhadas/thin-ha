package sim

import (
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
)

func TestFlapping(t *testing.T) {
	bus := newFakeBus()
	clk := clock.NewFake(epoch)
	s, _ := run(t, "flapping", bus, clk)
	bus.drain()
	const plug, contact = "0x00158d0000000301", "0x00158d0000000303"
	expect := func(ieee, state string) {
		t.Helper()
		if m := bus.until(t, ieee+"/availability"); m.payload != `{"state":"`+state+`"}` || !m.retain {
			t.Fatalf("%s = %+v, want %s", ieee, m, state)
		}
	}
	// Contact: every 100 s, down 20 s → offline at 80 s, online at 100 s.
	// Plug: every 2 min, down 30 s → offline at 90 s, online at 120 s,
	// offline at 210 s.
	clk.Advance(80 * time.Second)
	expect(contact, "offline")
	clk.Advance(10 * time.Second)
	expect(plug, "offline")
	clk.Advance(10 * time.Second)
	expect(contact, "online")
	if st, ok := s.State(plug); !ok || st == nil {
		t.Fatal("plug state lost")
	}
	clk.Advance(20 * time.Second)
	expect(plug, "online")
	clk.Advance(90 * time.Second)
	expect(plug, "offline")
}
