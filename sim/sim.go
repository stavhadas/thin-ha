// Package sim acts like Zigbee2MQTT on the core's MQTT broker, so the core,
// tests and the e2e suite run without a radio (testing.md §5). To the core
// it is indistinguishable from real Z2M.
//
// M0 covers the bridge topics, bridge/devices from fixtures and <device>/set.
// Events, requests, availability, faults and the control API come in M1.
package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
)

// BaseTopic is Z2M's default MQTT base topic.
const BaseTopic = "zigbee2mqtt"

// subID identifies the simulator's inline subscription on the broker.
const subID = 0x5157

// queueSize bounds the commands waiting to be applied. Beyond it, commands
// are dropped and logged, as a congested Z2M would.
const queueSize = 64

// Bus is the part of the broker the simulator uses.
type Bus interface {
	Publish(topic string, payload []byte, retain bool) error
	Subscribe(filter string, id int, h func(topic string, payload []byte)) error
	Unsubscribe(filter string, id int) error
}

// Received is a command that reached the simulator.
type Received struct {
	At      time.Time
	Device  string // friendly name
	Payload map[string]any
}

type device struct {
	ScenarioDevice
	state map[string]any
}

type command struct {
	at      time.Time
	target  string
	payload []byte
}

// Sim is one running simulated network.
type Sim struct {
	bus    Bus
	clk    clock.Clock
	sc     *Scenario
	logger *slog.Logger
	queue  chan command

	mu       sync.Mutex
	byName   map[string]*device // friendly name or ieee → device
	order    []*device
	received []Received
}

// New prepares a simulator for sc. Run starts it.
func New(bus Bus, clk clock.Clock, sc *Scenario, logger *slog.Logger) *Sim {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	s := &Sim{bus: bus, clk: clk, sc: sc, logger: logger, queue: make(chan command, queueSize), byName: map[string]*device{}}
	for _, sd := range sc.Devices {
		d := &device{ScenarioDevice: sd, state: maps.Clone(sc.fixtures[sd.Fixture].State)}
		s.byName[sd.FriendlyName], s.byName[sd.IEEE] = d, d
		s.order = append(s.order, d)
	}
	return s
}

// Run announces the bridge and its devices, then answers commands until ctx
// is cancelled. On return the bridge is reported offline.
func (s *Sim) Run(ctx context.Context) error {
	if err := s.announce(); err != nil {
		return err
	}
	if err := s.bus.Subscribe(BaseTopic+"/#", subID, s.onMessage); err != nil {
		return fmt.Errorf("sim: %w", err)
	}
	s.logger.Info("sim started", "scenario", s.sc.Name, "devices", len(s.order))

	for {
		select {
		case <-ctx.Done():
			_ = s.bus.Unsubscribe(BaseTopic+"/#", subID)
			if err := s.publishJSON("bridge/state", map[string]string{"state": "offline"}, true); err != nil {
				return err
			}
			s.logger.Info("sim stopped")
			return nil
		case c := <-s.queue:
			s.apply(c)
		}
	}
}

// Received returns the commands received so far, oldest first.
func (s *Sim) Received() []Received {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Received(nil), s.received...)
}

// State returns a copy of a device's current state, by friendly name or ieee.
func (s *Sim) State(name string) (map[string]any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.byName[name]
	if !ok {
		return nil, false
	}
	return maps.Clone(d.state), true
}

func (s *Sim) announce() error {
	if err := s.publishJSON("bridge/state", map[string]string{"state": "online"}, true); err != nil {
		return err
	}
	info := map[string]any{
		"version":     s.sc.Bridge.Version,
		"coordinator": s.sc.Bridge.Coordinator,
		"permit_join": false,
		"config":      map[string]any{},
	}
	if err := s.publishJSON("bridge/info", info, true); err != nil {
		return err
	}

	devices := make([]map[string]any, 0, len(s.order))
	for _, d := range s.order {
		entry := map[string]any{}
		for k, v := range s.sc.fixtures[d.Fixture].Device {
			entry[k] = v
		}
		entry["ieee_address"] = d.IEEE
		entry["friendly_name"] = d.FriendlyName
		devices = append(devices, entry)
	}
	if err := s.publishJSON("bridge/devices", devices, true); err != nil {
		return err
	}

	for _, d := range s.order {
		if err := s.publishJSON(d.FriendlyName, d.state, false); err != nil {
			return err
		}
	}
	return nil
}

// onMessage runs on the publisher's goroutine: it only queues.
func (s *Sim) onMessage(topic string, payload []byte) {
	rest, ok := strings.CutPrefix(topic, BaseTopic+"/")
	if !ok {
		return
	}
	target, ok := strings.CutSuffix(rest, "/set")
	if !ok || strings.HasPrefix(rest, "bridge/") {
		return
	}
	select {
	case s.queue <- command{at: s.clk.Now(), target: target, payload: payload}:
	default:
		s.logger.Warn("sim queue full, command dropped", "device", target)
	}
}

func (s *Sim) apply(c command) {
	var p map[string]any
	if err := json.Unmarshal(c.payload, &p); err != nil {
		s.logger.Warn("sim: set payload is not a JSON object", "device", c.target, "err", err)
		return
	}

	s.mu.Lock()
	d, ok := s.byName[c.target]
	if !ok {
		s.mu.Unlock()
		s.logger.Warn("sim: set for an unknown device", "device", c.target)
		return
	}
	s.received = append(s.received, Received{At: c.at, Device: d.FriendlyName, Payload: p})
	for k, v := range p {
		if _, known := d.state[k]; !known {
			continue // Z2M ignores properties the device does not expose.
		}
		if k == "state" && v == "TOGGLE" {
			v = map[bool]string{true: "OFF", false: "ON"}[d.state[k] == "ON"]
		}
		d.state[k] = v
	}
	state, name := maps.Clone(d.state), d.FriendlyName
	s.mu.Unlock()

	if err := s.publishJSON(name, state, false); err != nil {
		s.logger.Warn("sim: publish state", "device", name, "err", err)
	}
}

func (s *Sim) publishJSON(sub string, v any, retain bool) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("sim: %s: %w", sub, err)
	}
	if err := s.bus.Publish(BaseTopic+"/"+sub, b, retain); err != nil {
		return fmt.Errorf("sim: %w", err)
	}
	return nil
}
