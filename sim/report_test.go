package sim

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
)

func TestStep(t *testing.T) {
	rep := &Report{
		Walk:  map[string]Walk{"temperature": {Min: 20, Max: 20.2, Step: 0.1}},
		Cycle: map[string]Cycle{"occupancy": {Values: []any{false, true}, Chance: 1}},
	}
	st := map[string]any{"temperature": 20.1, "occupancy": false}
	rnd := rand.New(rand.NewPCG(1, 1)) //nolint:gosec // simulated values
	for range 50 {
		step(st, rep, rnd)
		if v := st["temperature"].(float64); v < 20 || v > 20.2 || v*10 != float64(int(v*10+0.5)) {
			t.Fatalf("temperature = %v", v)
		}
	}
	if st["occupancy"] != false { // 50 flips
		t.Fatalf("occupancy = %v", st["occupancy"])
	}
	// The same seed plays the same way.
	a, b := map[string]any{"temperature": 20.0}, map[string]any{"temperature": 20.0}
	ra, rb := rand.New(rand.NewPCG(7, 1)), rand.New(rand.NewPCG(7, 1)) //nolint:gosec // simulated values
	for range 10 {
		step(a, rep, ra)
		step(b, rep, rb)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("%v != %v", a, b)
	}
}

func TestReports(t *testing.T) {
	plug, err := Builtin.ReadFile("fixtures/generic-plug.json")
	if err != nil {
		t.Fatal(err)
	}
	const ieee = "0x00158d0000000501"
	fsys := fstest.MapFS{
		"fixtures/generic-plug.json": {Data: plug},
		"scenarios/s.json": {Data: []byte(`{"name":"s","devices":[{"fixture":"generic-plug","ieee":"` + ieee +
			`","report":{"every":"10s","walk":{"power":{"min":0,"max":100,"step":1}},"cycle":{"state":{"values":["ON","OFF"],"chance":1}}}}]}`)},
	}
	sc, err := Load(fsys, "scenarios/s.json")
	if err != nil {
		t.Fatal(err)
	}
	bus, clk := newFakeBus(), clock.NewFake(epoch)
	s := New(bus, clk, sc, nil)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = s.Run(ctx)
	}()
	defer func() { cancel(); wg.Wait() }()
	bus.waitSubscribed()
	bus.drain()

	clk.Advance(10 * time.Second)
	var got map[string]any
	if err := json.Unmarshal([]byte(bus.until(t, ieee).payload), &got); err != nil || got["state"] != "OFF" {
		t.Fatalf("report 1 = %v, %v", got, err)
	}
	// Offline devices don't report.
	if err := s.SetAvailable(ieee, false); err != nil {
		t.Fatal(err)
	}
	bus.until(t, ieee+"/availability")
	clk.Advance(10 * time.Second)
	if err := s.SetAvailable(ieee, true); err != nil {
		t.Fatal(err)
	}
	clk.Advance(10 * time.Second)
	if m := bus.next(t); m.topic != BaseTopic+"/"+ieee+"/availability" {
		t.Fatalf("offline report: %+v", m)
	}
	if m := bus.next(t); m.topic != BaseTopic+"/"+ieee || !json.Valid([]byte(m.payload)) {
		t.Fatalf("report 3 = %+v", m)
	}
}
