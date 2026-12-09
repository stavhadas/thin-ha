// Package sim acts like Zigbee2MQTT on the core's MQTT broker, so the core,
// tests and the e2e suite run without a radio (testing.md §5). To the core
// it is indistinguishable from real Z2M as the core configures it: base
// topic thinha/z2m and each device's friendly name set to its IEEE address
// (arch §5.2, §5.3).
//
// It covers the bridge topics, bridge/devices from fixtures, bridge/event
// joins and interviews, the permit_join request, availability and
// <ieee>/set. Tests drive it with Report, SetAvailable, SetBridgeOnline and
// Leave. Faults and the HTTP control API come later (testing.md §5.3).
package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log/slog"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
)

// BaseTopic is the MQTT base topic the core configures for Z2M (arch §5.2).
const BaseTopic = "thinha/z2m"

// InterviewTime is how long a simulated interview takes.
const InterviewTime = 2 * time.Second

// subID identifies the simulator's inline subscription on the broker.
const subID = 0x5157

// queueSize bounds the messages waiting to be handled. Beyond it, messages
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
	Device  string // IEEE address
	Payload map[string]any
}

// Interview phases of a device on the simulated network.
const (
	phaseReady        = "ready"
	phaseInterviewing = "interviewing"
	phaseFailed       = "failed"
)

type device struct {
	ieee      string
	fixture   string
	state     map[string]any
	online    bool
	phase     string
	supported bool
}

type message struct {
	at      time.Time
	target  string // ieee for /set, or "bridge/request/<name>"
	payload []byte
}

// Sim is one running simulated network.
type Sim struct {
	bus    Bus
	clk    clock.Clock
	sc     *Scenario
	logger *slog.Logger
	queue  chan message

	// mu guards the fields below and is held while publishing, so that
	// messages about the network go out in the order its state changed.
	mu          sync.Mutex
	devices     map[string]*device
	order       []*device
	received    []Received
	permitUntil time.Time
	timers      []clock.Timer // permit-join close and pending joins
	flaps       []clock.Timer // one per flapping or reporting device
	nextJoin    int
	rejoins     []Join // removed devices; they join again the next time pairing opens
	stopped     bool
}

// New prepares a simulator for sc. Run starts it.
func New(bus Bus, clk clock.Clock, sc *Scenario, logger *slog.Logger) *Sim {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	s := &Sim{bus: bus, clk: clk, sc: sc, logger: logger, queue: make(chan message, queueSize), devices: map[string]*device{}}
	for _, sd := range sc.Devices {
		s.add(&device{ieee: sd.IEEE, fixture: sd.Fixture, state: maps.Clone(sc.fixtures[sd.Fixture].State),
			online: !sd.Offline, phase: phaseReady, supported: true})
	}
	return s
}

func (s *Sim) add(d *device) {
	s.devices[d.ieee] = d
	s.order = append(s.order, d)
}

// Run announces the bridge and its devices, then answers messages until ctx
// is cancelled. On return the bridge is reported offline.
func (s *Sim) Run(ctx context.Context) error {
	if err := s.announce(); err != nil {
		return err
	}
	s.startFlaps()
	s.startReports()
	if err := s.bus.Subscribe(BaseTopic+"/#", subID, s.onMessage); err != nil {
		return fmt.Errorf("sim: %w", err)
	}
	s.logger.Info("sim started", "scenario", s.sc.Name, "devices", len(s.sc.Devices))

	for {
		select {
		case <-ctx.Done():
			_ = s.bus.Unsubscribe(BaseTopic+"/#", subID)
			s.mu.Lock()
			s.stopped = true
			s.stopTimers()
			for _, t := range s.flaps {
				t.Stop()
			}
			err := s.publishJSON("bridge/state", map[string]string{"state": "offline"}, true)
			s.mu.Unlock()
			s.logger.Info("sim stopped")
			return err
		case m := <-s.queue:
			if strings.HasPrefix(m.target, "bridge/request/") {
				s.request(m)
			} else {
				s.apply(m)
			}
		}
	}
}

// Received returns the commands received so far, oldest first.
func (s *Sim) Received() []Received {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Received(nil), s.received...)
}

// State returns a copy of a device's current state.
func (s *Sim) State(ieee string) (map[string]any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.devices[ieee]
	if !ok {
		return nil, false
	}
	return maps.Clone(d.state), true
}

// PermitJoin reports whether permit-join is open, and until when.
func (s *Sim) PermitJoin() (bool, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.permitOpen(), s.permitUntil
}

// Report merges values into a device's state and publishes the full state,
// as a device report would.
func (s *Sim) Report(ieee string, values map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.devices[ieee]
	if !ok {
		return fmt.Errorf("sim: unknown device %s", ieee)
	}
	maps.Copy(d.state, values)
	return s.publishJSON(d.ieee, d.state, false)
}

// SetAvailable marks a device online or offline.
func (s *Sim) SetAvailable(ieee string, online bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.devices[ieee]
	if !ok {
		return fmt.Errorf("sim: unknown device %s", ieee)
	}
	d.online = online
	return s.publishAvailability(d)
}

// SetBridgeOnline publishes bridge/state online or offline.
func (s *Sim) SetBridgeOnline(online bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.publishJSON("bridge/state", map[string]string{"state": map[bool]string{true: "online", false: "offline"}[online]}, true)
}

// Leave makes a device leave the network.
func (s *Sim) Leave(ieee string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.devices[ieee]; !ok {
		return fmt.Errorf("sim: unknown device %s", ieee)
	}
	s.drop(ieee)
	if err := s.event("device_leave", map[string]any{"ieee_address": ieee, "friendly_name": ieee}); err != nil {
		return err
	}
	return s.publishDevices()
}

func (s *Sim) announce() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.publishJSON("bridge/state", map[string]string{"state": "online"}, true); err != nil {
		return err
	}
	if err := s.publishInfo(); err != nil {
		return err
	}
	if err := s.publishDevices(); err != nil {
		return err
	}
	for _, d := range s.order {
		if err := s.publishAvailability(d); err != nil {
			return err
		}
		if err := s.publishJSON(d.ieee, d.state, false); err != nil {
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
	var target string
	switch {
	case strings.HasPrefix(rest, "bridge/request/"):
		target = rest
	case strings.HasPrefix(rest, "bridge/"):
		return
	default:
		if target, ok = strings.CutSuffix(rest, "/set"); !ok {
			return
		}
	}
	select {
	case s.queue <- message{at: s.clk.Now(), target: target, payload: payload}:
	default:
		s.logger.Warn("sim queue full, message dropped", "target", target)
	}
}

func (s *Sim) apply(m message) {
	var p map[string]any
	if err := json.Unmarshal(m.payload, &p); err != nil {
		s.logger.Warn("sim set payload is not a JSON object", "device", m.target, "err", err)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.devices[m.target]
	if !ok {
		s.logger.Warn("sim set for an unknown device", "device", m.target)
		return
	}
	s.received = append(s.received, Received{At: m.at, Device: d.ieee, Payload: p})
	if !d.online || d.phase != phaseReady {
		return // the command never reaches the device
	}
	for k, v := range p {
		cur, known := d.state[k]
		if !known {
			continue // Z2M ignores properties the device does not expose.
		}
		if v == "TOGGLE" {
			v = map[bool]string{true: "OFF", false: "ON"}[cur == "ON"]
		}
		d.state[k] = v
	}
	follow(d.state, p)
	if err := s.publishJSON(d.ieee, d.state, false); err != nil {
		s.logger.Warn("sim publish state failed", "device", d.ieee, "err", err)
	}
}

// follow updates the properties a real device changes along with a /set:
// the colour mode of a light, a cover's position and state, a lock's
// lock_state.
func follow(state, set map[string]any) {
	has := func(k string) bool { _, ok := state[k]; return ok }
	if _, ok := set["color_temp"]; ok && has("color_mode") {
		state["color_mode"] = "color_temp"
	}
	if c, ok := set["color"].(map[string]any); ok && has("color_mode") {
		state["color_mode"] = "xy"
		state["color"] = c
	}
	if has("position") {
		switch set["state"] {
		case "OPEN":
			state["position"] = 100.0
		case "CLOSE":
			state["position"] = 0.0
		}
		if pos, ok := set["position"].(float64); ok {
			state["state"] = map[bool]string{true: "OPEN", false: "CLOSE"}[pos > 0]
		}
	}
	if has("lock_state") {
		switch set["state"] {
		case "LOCK":
			state["lock_state"] = "locked"
		case "UNLOCK":
			state["lock_state"] = "unlocked"
		}
	}
}

// drop forgets a device. The caller holds s.mu.
func (s *Sim) drop(ieee string) {
	delete(s.devices, ieee)
	for i, d := range s.order {
		if d.ieee == ieee {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
}

// remove answers bridge/request/device/remove. A device that is offline
// doesn't answer the leave request, so it is removed only with force.
// The caller holds s.mu.
func (s *Sim) remove(id string, force bool, resp map[string]any) {
	d, ok := s.devices[id]
	switch {
	case !ok:
		resp["status"], resp["error"] = "error", "Device '"+id+"' does not exist"
		return
	case !d.online && !force:
		resp["status"], resp["error"] = "error", "Failed to remove device '"+id+"' (block: false, force: false) (Error: timeout)"
		return
	}
	s.drop(id)
	s.rejoins = append(s.rejoins, Join{Fixture: d.fixture, IEEE: id, After: Duration(InterviewTime), Interview: InterviewSuccessful})
	resp["data"] = map[string]any{"id": id, "block": false, "force": force}
	s.logOnErr(s.publishDevices())
}

// request answers bridge/request/<name>.
func (s *Sim) request(m message) {
	name := strings.TrimPrefix(m.target, "bridge/request/")
	var req struct {
		Time        *float64 `json:"time"`
		Value       *bool    `json:"value"`
		ID          string   `json:"id"`
		Force       bool     `json:"force"`
		Transaction any      `json:"transaction"`
	}
	resp := map[string]any{"status": "ok"}
	err := json.Unmarshal(m.payload, &req)
	if req.Transaction != nil {
		resp["transaction"] = req.Transaction
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err != nil:
		resp["status"], resp["error"] = "error", "invalid JSON"
	case name == "device/remove":
		s.remove(req.ID, req.Force, resp)
	case name != "permit_join":
		resp["status"], resp["error"] = "error", "unsupported request "+name
	default:
		secs := 0
		switch {
		case req.Time != nil:
			secs = int(*req.Time)
		case req.Value != nil && *req.Value:
			secs = 254
		}
		if secs < 0 || secs > 254 {
			resp["status"], resp["error"] = "error", "time must be 0-254"
			break
		}
		s.setPermitJoin(secs)
		resp["data"] = map[string]any{"time": secs}
	}
	if err := s.publishJSON("bridge/response/"+name, resp, false); err != nil {
		s.logger.Warn("sim publish response failed", "request", name, "err", err)
	}
}

// setPermitJoin opens permit-join for secs seconds (0 closes it) and
// schedules the scenario's pending joins. The caller holds s.mu.
func (s *Sim) setPermitJoin(secs int) {
	s.stopTimers()
	if secs == 0 {
		s.permitUntil = time.Time{}
		s.publishInfoOrLog()
		return
	}
	d := time.Duration(secs) * time.Second
	s.permitUntil = s.clk.Now().Add(d)
	s.timers = append(s.timers, s.clk.AfterFunc(d, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.stopped {
			return
		}
		s.permitUntil = time.Time{}
		s.publishInfoOrLog()
	}))
	for i := s.nextJoin; i < len(s.sc.Joins); i++ {
		j := s.sc.Joins[i]
		if time.Duration(j.After) >= d {
			break
		}
		s.timers = append(s.timers, s.clk.AfterFunc(time.Duration(j.After), func() { s.join(i) }))
	}
	for _, j := range s.rejoins {
		s.timers = append(s.timers, s.clk.AfterFunc(time.Duration(j.After), func() { s.rejoin(j) }))
	}
	s.publishInfoOrLog()
}

// startFlaps schedules the scenario's flapping devices: offline after
// Every-Down, online again after Down, and so on.
func (s *Sim) startFlaps() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sd := range s.sc.Devices {
		if sd.Flap == nil {
			continue
		}
		i := len(s.flaps)
		s.flaps = append(s.flaps, nil)
		up, down := time.Duration(sd.Flap.Every-sd.Flap.Down), time.Duration(sd.Flap.Down)
		var flip func(online bool)
		flip = func(online bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.stopped {
				return
			}
			next := up
			if d, ok := s.devices[sd.IEEE]; ok {
				d.online = online
				if err := s.publishAvailability(d); err != nil {
					s.logger.Warn("sim publish availability failed", "ieee", sd.IEEE, "err", err)
				}
			}
			if !online {
				next = down
			}
			s.flaps[i] = s.clk.AfterFunc(next, func() { flip(!online) })
		}
		s.flaps[i] = s.clk.AfterFunc(up, func() { flip(false) })
	}
}

// startReports schedules the scenario's periodic reports.
func (s *Sim) startReports() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sd := range s.sc.Devices {
		rep := sd.Report
		if rep == nil {
			continue
		}
		h := fnv.New64a()
		_, _ = h.Write([]byte(sd.IEEE))
		rnd := rand.New(rand.NewPCG(h.Sum64(), 1)) //nolint:gosec // simulated values, not security
		i := len(s.flaps)
		s.flaps = append(s.flaps, nil)
		var tick func()
		tick = func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.stopped {
				return
			}
			if d, ok := s.devices[sd.IEEE]; ok && d.online {
				step(d.state, rep, rnd)
				if err := s.publishJSON(d.ieee, d.state, false); err != nil {
					s.logger.Warn("sim publish report failed", "ieee", sd.IEEE, "err", err)
				}
			}
			s.flaps[i] = s.clk.AfterFunc(time.Duration(rep.Every), tick)
		}
		s.flaps[i] = s.clk.AfterFunc(time.Duration(rep.Every), tick)
	}
}

// step moves a device's state for one report. Keys are visited in sorted
// order so that the seeded randomness repeats.
func step(state map[string]any, rep *Report, rnd *rand.Rand) {
	for _, k := range slices.Sorted(maps.Keys(rep.Walk)) {
		w := rep.Walk[k]
		v, _ := state[k].(float64)
		v = math.Min(w.Max, math.Max(w.Min, v+w.Step*float64(rnd.IntN(3)-1)))
		state[k] = math.Round(v/w.Step) * w.Step
		state[k] = math.Round(state[k].(float64)*1e6) / 1e6
	}
	for _, k := range slices.Sorted(maps.Keys(rep.Cycle)) {
		c := rep.Cycle[k]
		if rnd.Float64() >= c.Chance {
			continue
		}
		next := 0
		for j, v := range c.Values {
			if v == state[k] {
				next = (j + 1) % len(c.Values)
			}
		}
		state[k] = c.Values[next]
	}
}

func (s *Sim) stopTimers() {
	for _, t := range s.timers {
		t.Stop()
	}
	s.timers = nil
}

func (s *Sim) permitOpen() bool {
	return !s.permitUntil.IsZero() && s.clk.Now().Before(s.permitUntil)
}

// join makes scenario join i happen: the device joins and its interview
// starts; InterviewTime later it ends.
func (s *Sim) join(i int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || i != s.nextJoin || !s.permitOpen() {
		return
	}
	s.nextJoin++
	s.joinLocked(s.sc.Joins[i])
}

// rejoin makes a removed device join again.
func (s *Sim) rejoin(j Join) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.rejoins, func(r Join) bool { return r.IEEE == j.IEEE })
	if s.stopped || i < 0 || !s.permitOpen() {
		return
	}
	s.rejoins = slices.Delete(s.rejoins, i, i+1)
	s.joinLocked(j)
}

// joinLocked runs one join. The caller holds s.mu.
func (s *Sim) joinLocked(j Join) {
	d := &device{ieee: j.IEEE, fixture: j.Fixture, state: maps.Clone(s.sc.fixtures[j.Fixture].State),
		online: true, phase: phaseInterviewing}
	s.add(d)
	ids := map[string]any{"ieee_address": d.ieee, "friendly_name": d.ieee}
	s.logOnErr(s.event("device_joined", ids))
	s.logOnErr(s.event("device_interview", with(ids, "status", "started")))
	s.logOnErr(s.publishDevices())

	s.clk.AfterFunc(InterviewTime, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.stopped || s.devices[d.ieee] != d {
			return
		}
		if j.Interview == InterviewFailed {
			d.phase = phaseFailed
			s.logOnErr(s.event("device_interview", with(ids, "status", "failed")))
			s.logOnErr(s.publishDevices())
			return
		}
		d.phase, d.supported = phaseReady, j.Interview == InterviewSuccessful
		data := with(with(ids, "status", "successful"), "supported", d.supported)
		data["definition"] = s.sc.fixtures[d.fixture].Device["definition"]
		s.logOnErr(s.event("device_interview", data))
		s.logOnErr(s.publishDevices())
		s.logOnErr(s.publishAvailability(d))
		s.logOnErr(s.publishJSON(d.ieee, d.state, false))
	})
}

func with(m map[string]any, k string, v any) map[string]any {
	out := maps.Clone(m)
	out[k] = v
	return out
}

func (s *Sim) logOnErr(err error) {
	if err != nil {
		s.logger.Warn("sim publish failed", "err", err)
	}
}

func (s *Sim) publishInfoOrLog() { s.logOnErr(s.publishInfo()) }

// The publish helpers below are called with s.mu held.

func (s *Sim) event(typ string, data map[string]any) error {
	return s.publishJSON("bridge/event", map[string]any{"type": typ, "data": data}, false)
}

func (s *Sim) publishInfo() error {
	info := map[string]any{
		"version":     s.sc.Bridge.Version,
		"coordinator": s.sc.Bridge.Coordinator,
		"permit_join": s.permitOpen(),
		"config":      map[string]any{},
	}
	if s.permitOpen() {
		info["permit_join_end"] = s.permitUntil.UnixMilli()
	}
	return s.publishJSON("bridge/info", info, true)
}

func (s *Sim) publishDevices() error {
	devices := make([]map[string]any, 0, len(s.order))
	for _, d := range s.order {
		entry := map[string]any{}
		for k, v := range s.sc.fixtures[d.fixture].Device {
			entry[k] = v
		}
		entry["ieee_address"] = d.ieee
		entry["friendly_name"] = d.ieee
		switch d.phase {
		case phaseInterviewing:
			entry["interviewing"], entry["interview_completed"], entry["interview_state"] = true, false, "IN_PROGRESS"
			entry["supported"], entry["definition"] = false, nil
		case phaseFailed:
			entry["interviewing"], entry["interview_completed"], entry["interview_state"] = false, false, "FAILED"
			entry["supported"], entry["definition"] = false, nil
		default:
			if !d.supported {
				entry["supported"] = false
			}
		}
		devices = append(devices, entry)
	}
	return s.publishJSON("bridge/devices", devices, true)
}

func (s *Sim) publishAvailability(d *device) error {
	return s.publishJSON(d.ieee+"/availability", map[string]string{"state": map[bool]string{true: "online", false: "offline"}[d.online]}, true)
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
