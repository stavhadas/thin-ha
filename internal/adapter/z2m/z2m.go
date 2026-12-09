// Package z2m is the Zigbee2MQTT adapter: MQTT topic mapping, exposes to
// entities, commands, availability and permit-join (FR-01–09, arch §5.2,
// §5.4). It is the only package that knows Z2M topics and payloads
// (arch §4.2).
package z2m

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/clock"
)

// Defaults (arch §5.2).
const (
	DefaultBaseTopic      = "thinha/z2m"
	DefaultRequestTimeout = 10 * time.Second
	Name                  = "zigbee"
)

const (
	subID       = 0x5a32
	inboxSize   = 1024
	eventsSize  = 1024
	reasonStart = "starting"
)

// Reasons the adapter is not ready.
const (
	ReasonBridgeOffline = "bridge_offline"
)

// Bus is the part of the MQTT broker the adapter uses.
type Bus interface {
	Publish(topic string, payload []byte, retain bool) error
	Subscribe(filter string, id int, h func(topic string, payload []byte)) error
	Unsubscribe(filter string, id int) error
}

// Options configures an Adapter.
type Options struct {
	Bus            Bus
	Clock          clock.Clock
	Logger         *slog.Logger
	BaseTopic      string        // default DefaultBaseTopic
	RequestTimeout time.Duration // default DefaultRequestTimeout
	Port           string        // serial port, reported in Status
}

type device struct {
	dev  adapter.Device
	caps []capMap
}

type message struct {
	topic   string
	payload []byte
}

type response struct {
	Status string          `json:"status"`
	Error  string          `json:"error"`
	Data   json.RawMessage `json:"data"`
}

// Adapter talks to Zigbee2MQTT over the embedded broker.
type Adapter struct {
	opts   Options
	inbox  chan message
	events chan adapter.Event

	emitMu sync.Mutex // guards closed and sends on events
	closed bool

	mu       sync.Mutex
	status   adapter.Status
	override *adapter.Status // set by the supervisor while Z2M isn't running
	devices  map[string]*device
	order    []string
	pending  map[string]chan response
	txn      int
}

// New returns an adapter. Run starts it.
func New(opts Options) *Adapter {
	if opts.BaseTopic == "" {
		opts.BaseTopic = DefaultBaseTopic
	}
	if opts.RequestTimeout <= 0 {
		opts.RequestTimeout = DefaultRequestTimeout
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	return &Adapter{
		opts:    opts,
		inbox:   make(chan message, inboxSize),
		events:  make(chan adapter.Event, eventsSize),
		status:  adapter.Status{State: adapter.StatusStarting, Reason: reasonStart, Coordinator: adapter.Coordinator{Port: opts.Port}},
		devices: map[string]*device{},
		pending: map[string]chan response{},
	}
}

// Name returns "zigbee".
func (a *Adapter) Name() string { return Name }

// Events delivers adapter events. It is closed when Run returns.
func (a *Adapter) Events() <-chan adapter.Event { return a.events }

// Status returns the current status.
func (a *Adapter) Status() adapter.Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.current()
}

func (a *Adapter) current() adapter.Status {
	if a.override != nil {
		s := *a.override
		s.Coordinator, s.Network = a.status.Coordinator, a.status.Network
		return s
	}
	return a.status
}

// SetProcessStatus lets the supervisor report that Z2M isn't running
// (state starting, degraded or down, with a reason). A nil status clears
// it, and the bridge's own state applies again. A non-empty coordinator
// port in s is the port the supervisor detected; it is kept.
func (a *Adapter) SetProcessStatus(s *adapter.Status) {
	a.mu.Lock()
	before := a.current()
	if s != nil && s.Coordinator.Port != "" {
		a.status.Coordinator.Port = s.Coordinator.Port
	}
	a.override = s
	after := a.current()
	a.mu.Unlock()
	if !statusEqual(before, after) {
		a.emit(adapter.Event{Kind: adapter.EventStatus, At: a.opts.Clock.Now()})
	}
}

// Devices returns the current device list.
func (a *Adapter) Devices() []adapter.Device {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]adapter.Device, 0, len(a.order))
	for _, id := range a.order {
		d := a.devices[id].dev
		d.Capabilities = slices.Clone(d.Capabilities)
		out = append(out, d)
	}
	return out
}

// Run subscribes to Z2M's topics and handles messages until ctx is done.
func (a *Adapter) Run(ctx context.Context) error {
	defer func() {
		a.emitMu.Lock()
		a.closed = true
		close(a.events)
		a.emitMu.Unlock()
	}()
	filter := a.opts.BaseTopic + "/#"
	if err := a.opts.Bus.Subscribe(filter, subID, a.onMessage); err != nil {
		return fmt.Errorf("z2m: %w", err)
	}
	defer func() { _ = a.opts.Bus.Unsubscribe(filter, subID) }()
	for {
		select {
		case <-ctx.Done():
			return nil
		case m := <-a.inbox:
			a.handle(m)
		}
	}
}

// onMessage runs on the publisher's goroutine: it only queues.
func (a *Adapter) onMessage(topic string, payload []byte) {
	select {
	case a.inbox <- message{topic: topic, payload: append([]byte(nil), payload...)}:
	default:
		a.opts.Logger.Warn("z2m inbox full, message dropped", "topic", topic)
	}
}

func (a *Adapter) handle(m message) {
	rest, ok := strings.CutPrefix(m.topic, a.opts.BaseTopic+"/")
	if !ok {
		return
	}
	switch {
	case rest == "bridge/state":
		a.onBridgeState(m.payload)
	case rest == "bridge/info":
		a.onBridgeInfo(m.payload)
	case rest == "bridge/devices":
		a.onDevices(m.payload)
	case rest == "bridge/event":
		a.onEvent(m.payload)
	case strings.HasPrefix(rest, "bridge/response/"):
		a.onResponse(m.payload)
	case strings.HasPrefix(rest, "bridge/"):
	case strings.HasSuffix(rest, "/availability"):
		a.onAvailability(strings.TrimSuffix(rest, "/availability"), m.payload)
	case !strings.Contains(rest, "/"):
		a.onState(rest, m.payload)
	}
}

// onlineValue reads {"state":"online"} or the legacy plain "online".
func onlineValue(payload []byte) (online, ok bool) {
	var obj struct {
		State string `json:"state"`
	}
	s := string(payload)
	if json.Unmarshal(payload, &obj) == nil && obj.State != "" {
		s = obj.State
	}
	switch s {
	case "online":
		return true, true
	case "offline":
		return false, true
	}
	return false, false
}

func (a *Adapter) onBridgeState(payload []byte) {
	online, ok := onlineValue(payload)
	if !ok {
		a.opts.Logger.Warn("z2m bridge state not understood")
		return
	}
	a.updateStatus(func(s *adapter.Status) {
		if online {
			// The supervisor reports "starting" until the bridge comes online.
			if a.override != nil && a.override.State == adapter.StatusStarting {
				a.override = nil
			}
			s.State, s.Reason = adapter.StatusReady, ""
		} else {
			s.State, s.Reason = adapter.StatusDown, ReasonBridgeOffline
			s.PermitJoin, s.PermitJoinUntil = false, time.Time{}
		}
	})
}

func (a *Adapter) onBridgeInfo(payload []byte) {
	var info struct {
		Coordinator struct {
			Type string         `json:"type"`
			Meta map[string]any `json:"meta"`
		} `json:"coordinator"`
		Network struct {
			Channel       int `json:"channel"`
			PanID         int `json:"pan_id"`
			ExtendedPanID any `json:"extended_pan_id"`
		} `json:"network"`
		PermitJoin    bool    `json:"permit_join"`
		PermitJoinEnd float64 `json:"permit_join_end"`
	}
	if err := json.Unmarshal(payload, &info); err != nil {
		a.opts.Logger.Warn("z2m bridge info not understood", "err", err)
		return
	}
	a.updateStatus(func(s *adapter.Status) {
		s.Coordinator.Family = family(info.Coordinator.Type)
		s.Coordinator.Firmware = firmware(info.Coordinator.Meta)
		s.Network = adapter.Network{Channel: info.Network.Channel, PanID: info.Network.PanID,
			ExtPanID: fmt.Sprint(orNil(info.Network.ExtendedPanID))}
		s.PermitJoin, s.PermitJoinUntil = info.PermitJoin, time.Time{}
		if info.PermitJoin && info.PermitJoinEnd > 0 {
			s.PermitJoinUntil = time.UnixMilli(int64(info.PermitJoinEnd)).UTC()
		}
	})
}

func orNil(v any) any {
	if v == nil {
		return ""
	}
	return v
}

// family maps Z2M's coordinator type to the API's families (ZigbeeStatus).
func family(t string) string {
	switch l := strings.ToLower(t); {
	case strings.Contains(l, "zstack"):
		return "zstack"
	case strings.Contains(l, "ember"), strings.Contains(l, "ezsp"):
		return "ezsp"
	case strings.Contains(l, "deconz"), strings.Contains(l, "conbee"):
		return "deconz"
	}
	return ""
}

// firmware reads the coordinator firmware from bridge/info meta: ember and
// zstack report it differently.
func firmware(meta map[string]any) string {
	for _, k := range []string{"revision", "version"} {
		switch v := meta[k].(type) {
		case string:
			return v
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	return ""
}

func (a *Adapter) updateStatus(f func(*adapter.Status)) {
	a.mu.Lock()
	before := a.current()
	f(&a.status)
	after := a.current()
	a.mu.Unlock()
	if !statusEqual(before, after) {
		a.emit(adapter.Event{Kind: adapter.EventStatus, At: a.opts.Clock.Now()})
	}
}

func statusEqual(a, b adapter.Status) bool {
	return a.State == b.State && a.Reason == b.Reason && a.PermitJoin == b.PermitJoin &&
		a.PermitJoinUntil.Equal(b.PermitJoinUntil) && a.Coordinator == b.Coordinator && a.Network == b.Network
}

// bridgeDevice is one entry of bridge/devices.
type bridgeDevice struct {
	IEEE               string `json:"ieee_address"`
	Type               string `json:"type"`
	Supported          bool   `json:"supported"`
	Interviewing       bool   `json:"interviewing"`
	InterviewCompleted bool   `json:"interview_completed"`
	InterviewState     string `json:"interview_state"`
	Manufacturer       string `json:"manufacturer"`
	ModelID            string `json:"model_id"`
	PowerSource        string `json:"power_source"`
	SoftwareBuildID    string `json:"software_build_id"`
	Definition         *struct {
		Model       string          `json:"model"`
		Vendor      string          `json:"vendor"`
		Description string          `json:"description"`
		Exposes     json.RawMessage `json:"exposes"`
	} `json:"definition"`
}

func (a *Adapter) onDevices(payload []byte) {
	var list []bridgeDevice
	if err := json.Unmarshal(payload, &list); err != nil {
		a.opts.Logger.Warn("z2m bridge devices not understood", "err", err)
		return
	}
	devices := map[string]*device{}
	var order []string
	for _, bd := range list {
		if bd.Type == "Coordinator" || bd.IEEE == "" {
			continue
		}
		d := toDevice(bd)
		devices[bd.IEEE] = d
		order = append(order, bd.IEEE)
	}
	a.mu.Lock()
	a.devices, a.order = devices, order
	a.mu.Unlock()
	a.emit(adapter.Event{Kind: adapter.EventDevices, At: a.opts.Clock.Now()})
}

func toDevice(bd bridgeDevice) *device {
	d := &device{dev: adapter.Device{
		ID: bd.IEEE, Manufacturer: bd.Manufacturer, Model: bd.ModelID, Firmware: bd.SoftwareBuildID,
		PowerSource: powerSource(bd.PowerSource), Interview: interview(bd), Supported: bd.Supported && bd.Definition != nil,
	}}
	if bd.Definition != nil {
		d.dev.Manufacturer = orDefault(bd.Definition.Vendor, d.dev.Manufacturer)
		d.dev.Model = orDefault(bd.Definition.Model, d.dev.Model)
		d.dev.Description = bd.Definition.Description
	}
	if d.dev.Supported && d.dev.Interview == adapter.InterviewSuccessful {
		d.caps = mapExposes(bd.Definition.Exposes)
		for _, c := range d.caps {
			d.dev.Capabilities = append(d.dev.Capabilities, c.Capability)
		}
	}
	return d
}

func interview(bd bridgeDevice) string {
	switch bd.InterviewState {
	case "SUCCESSFUL":
		return adapter.InterviewSuccessful
	case "FAILED":
		return adapter.InterviewFailed
	case "IN_PROGRESS", "PENDING":
		return adapter.InterviewPending
	}
	switch {
	case bd.InterviewCompleted:
		return adapter.InterviewSuccessful
	case bd.Interviewing:
		return adapter.InterviewPending
	}
	return adapter.InterviewFailed
}

func powerSource(s string) string {
	switch {
	case s == "Battery":
		return adapter.PowerBattery
	case strings.HasPrefix(s, "Mains"), s == "DC Source":
		return adapter.PowerMains
	}
	return adapter.PowerUnknown
}

func (a *Adapter) onEvent(payload []byte) {
	var ev struct {
		Type string `json:"type"`
		Data struct {
			IEEE      string `json:"ieee_address"`
			Status    string `json:"status"`
			Supported bool   `json:"supported"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &ev); err != nil || ev.Data.IEEE == "" {
		return
	}
	out := adapter.Event{At: a.opts.Clock.Now(), DeviceID: ev.Data.IEEE}
	switch ev.Type {
	case "device_joined":
		out.Kind = adapter.EventJoined
	case "device_leave":
		out.Kind = adapter.EventLeft
	case "device_interview":
		out.Kind = adapter.EventInterview
		switch ev.Data.Status {
		case "started":
			out.Interview = adapter.InterviewPending
		case "successful":
			out.Interview, out.Supported = adapter.InterviewSuccessful, ev.Data.Supported
		case "failed":
			out.Interview = adapter.InterviewFailed
		default:
			return
		}
	default:
		return
	}
	a.emit(out)
}

func (a *Adapter) onAvailability(ieee string, payload []byte) {
	online, ok := onlineValue(payload)
	if !ok {
		return
	}
	a.emit(adapter.Event{Kind: adapter.EventAvailability, At: a.opts.Clock.Now(), DeviceID: ieee, Available: online})
}

func (a *Adapter) onState(ieee string, payload []byte) {
	a.mu.Lock()
	d, ok := a.devices[ieee]
	a.mu.Unlock()
	if !ok {
		return
	}
	var p map[string]any
	if err := json.Unmarshal(payload, &p); err != nil {
		return
	}
	var values []adapter.Value
	now := a.opts.Clock.Now()
	for i := range d.caps {
		if v, ok := d.caps[i].value(p, now); ok {
			values = append(values, v)
		}
	}
	if len(values) > 0 {
		a.emit(adapter.Event{Kind: adapter.EventState, At: now, DeviceID: ieee, Values: values})
	}
}

func (a *Adapter) onResponse(payload []byte) {
	var r struct {
		response
		Transaction any `json:"transaction"`
	}
	if err := json.Unmarshal(payload, &r); err != nil || r.Transaction == nil {
		return
	}
	id := fmt.Sprint(r.Transaction)
	a.mu.Lock()
	ch, ok := a.pending[id]
	delete(a.pending, id)
	a.mu.Unlock()
	if ok {
		ch <- r.response
	}
}

// emit queues an event without blocking the message loop. The consumer
// (service) is fast; if it falls a whole queue behind, events are dropped
// and logged rather than stalling MQTT.
func (a *Adapter) emit(ev adapter.Event) {
	a.emitMu.Lock()
	defer a.emitMu.Unlock()
	if a.closed {
		return
	}
	select {
	case a.events <- ev:
	default:
		a.opts.Logger.Warn("z2m event queue full, event dropped", "kind", ev.Kind, "device", ev.DeviceID)
	}
}

// Command sends a domain command to a device.
func (a *Adapter) Command(_ context.Context, cmd adapter.Command) error {
	a.mu.Lock()
	ready := a.current().State == adapter.StatusReady
	d, ok := a.devices[cmd.DeviceID]
	a.mu.Unlock()
	if !ready {
		return adapter.ErrUnavailable
	}
	if !ok {
		return adapter.ErrUnknownDevice
	}
	i := slices.IndexFunc(d.caps, func(c capMap) bool { return c.Key == cmd.Key })
	if i < 0 {
		return adapter.ErrUnknownDevice
	}
	p, err := d.caps[i].payload(cmd)
	if err != nil {
		return err
	}
	return a.publish(cmd.DeviceID+"/set", p)
}

// PermitJoin opens permit-join for seconds, or closes it with 0, and waits
// for Z2M's answer.
func (a *Adapter) PermitJoin(ctx context.Context, seconds int) error {
	if seconds < 0 || seconds > 254 {
		return fmt.Errorf("z2m: permit_join time %d out of range", seconds)
	}
	_, err := a.request(ctx, "permit_join", map[string]any{"time": seconds}, a.opts.RequestTimeout)
	return err
}

// removeTimeout bounds a device removal: Z2M waits for the device's leave
// answer, which a sleeping battery device can take a while to give.
const removeTimeout = 60 * time.Second

// RemoveDevice sends bridge/request/device/remove (arch §5.2).
func (a *Adapter) RemoveDevice(ctx context.Context, id string, force bool) error {
	_, err := a.request(ctx, "device/remove", map[string]any{"id": id, "force": force}, max(removeTimeout, a.opts.RequestTimeout))
	return err
}

// request sends bridge/request/<name> and waits for the matching response.
func (a *Adapter) request(ctx context.Context, name string, body map[string]any, timeout time.Duration) (json.RawMessage, error) {
	a.mu.Lock()
	if a.current().State != adapter.StatusReady {
		a.mu.Unlock()
		return nil, adapter.ErrUnavailable
	}
	a.txn++
	id := "thinha-" + strconv.Itoa(a.txn)
	ch := make(chan response, 1)
	a.pending[id] = ch
	a.mu.Unlock()
	cleanup := func() {
		a.mu.Lock()
		delete(a.pending, id)
		a.mu.Unlock()
	}

	body = maps.Clone(body)
	body["transaction"] = id
	if err := a.publish("bridge/request/"+name, body); err != nil {
		cleanup()
		return nil, err
	}
	select {
	case r := <-ch:
		if r.Status != "ok" {
			return nil, fmt.Errorf("z2m: %s: %s: %w", name, orDefault(r.Error, r.Status), adapter.ErrRejected)
		}
		return r.Data, nil
	case <-a.opts.Clock.After(timeout):
		cleanup()
		return nil, fmt.Errorf("z2m: %s: %w", name, adapter.ErrTimeout)
	case <-ctx.Done():
		cleanup()
		return nil, errors.Join(adapter.ErrTimeout, ctx.Err())
	}
}

func (a *Adapter) publish(sub string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("z2m: %w", err)
	}
	if err := a.opts.Bus.Publish(a.opts.BaseTopic+"/"+sub, b, false); err != nil {
		return fmt.Errorf("z2m: %w", adapter.ErrUnavailable)
	}
	return nil
}
