// Package service holds the use cases the API calls: queries over the
// registry and state, commands, pairing, and the reconciliation of adapter
// events into registry and state (arch §5.5). Authorization is checked here
// (dev-guidelines security rules), not in httpapi.
package service

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/auth"
	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/registry"
	"github.com/stavhadas/thin-ha/internal/remote"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
	"github.com/stavhadas/thin-ha/internal/system"
)

// Event types published on the bus besides state_changed (ws-protocol §4).
const (
	EventEntityAdded       = "entity_added"
	EventDeviceAdded       = "device_added"
	EventDeviceUpdated     = "device_updated"
	EventAdapterStatus     = "adapter_status"
	EventPermitJoin        = "permit_join"
	EventDeviceJoined      = "device_joined"
	EventDeviceInterviewed = "device_interviewed"
	EventDeviceLeft        = "device_left"
)

// Topics of subscribe_events (ws-protocol §3.2) and the events in each.
var Topics = map[string][]string{
	"zigbee":         {EventAdapterStatus, EventPermitJoin, EventDeviceJoined, EventDeviceInterviewed, EventDeviceLeft},
	"device":         {EventDeviceAdded, EventDeviceUpdated, EventDeviceRemoved},
	"link":           {EventLinkAdded, EventLinkUpdated, EventLinkRemoved},
	"notification":   {EventNotification},
	"remote":         {EventRemote},
	"automation_run": {EventAutomationRun},
}

// permitTick is how often a permit_join event repeats while pairing is open.
const permitTick = 5 * time.Second

// Options wires a Service.
type Options struct {
	Registry *registry.Registry
	States   *state.Store
	// Adapter is the primary (Zigbee) adapter; GET /zigbee reports it.
	Adapter adapter.Adapter
	// Adapters are further device adapters (Yeelight). Each device belongs
	// to the adapter named in its registry row.
	Adapters []adapter.Adapter
	Clock    clock.Clock
	Logger   *slog.Logger
	// Settings reads and changes the settings; nil serves the defaults
	// read-only.
	Settings *system.Manager
	// History reads recorded history; nil answers history queries with an
	// internal error.
	History HistoryReader
	// FlushHistory writes the recorder's pending rows; history and logbook
	// queries call it first, so they see what happened up to now even
	// though the recorder writes only every few minutes (decision 0010).
	FlushHistory func(ctx context.Context)
	// DB keeps links, scenes, helpers, automations, traces and
	// notifications; nil makes their edits fail.
	DB *store.DB
	// Auth manages users, sessions and tokens; nil refuses every login.
	Auth *auth.Manager
	// Certs holds the HTTPS certificate; nil when HTTPS is off.
	Certs *system.Certs
	// Remote runs remote access; nil when it isn't wired.
	Remote *remote.Manager
}

// Service is the core's use-case layer. It is safe for concurrent use.
type Service struct {
	reg    *registry.Registry
	states *state.Store
	ad     adapter.Adapter   // the primary adapter
	ads    []adapter.Adapter // all adapters, the primary first
	clk    clock.Clock
	log    *slog.Logger

	settings *system.Manager
	history  HistoryReader
	flushH   func(ctx context.Context)
	db       *store.DB
	auth     *auth.Manager
	certs    *system.Certs
	remote   *remote.Manager
	remoteMu sync.Mutex // guards the stored remoteState

	linkMu sync.Mutex
	links  map[string]*linkEntry

	helpers helpers
	scenes  scenes
	autos   automations

	mu          sync.Mutex
	known       map[string]bool // entity IDs already announced
	deviceAvail map[string]bool // last availability report per device
	permit      clock.Timer
}

// New returns a service. Run starts reconciliation.
func New(opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	s := &Service{reg: opts.Registry, states: opts.States, ad: opts.Adapter, clk: opts.Clock, log: opts.Logger,
		settings: opts.Settings, history: opts.History, flushH: opts.FlushHistory, db: opts.DB, auth: opts.Auth, certs: opts.Certs, remote: opts.Remote, links: map[string]*linkEntry{},
		helpers: helpers{all: map[string]*helperRun{}}, scenes: scenes{all: map[string]store.DocRow{}},
		autos: automations{all: map[string]store.DocRow{}, traces: map[string]json.RawMessage{}},
		known: map[string]bool{}, deviceAvail: map[string]bool{}}
	for _, a := range append([]adapter.Adapter{opts.Adapter}, opts.Adapters...) {
		if a != nil {
			s.ads = append(s.ads, a)
		}
	}
	for _, e := range s.reg.Entities() {
		if e.DeviceID == "" {
			continue // a helper's: LoadHelpers adds it
		}
		s.known[e.ID] = true
		s.states.EnsureWith(e.ID, false, capabilities(e.Capabilities)) // unavailable until the adapter is ready
	}
	return s
}

// Load reads the saved links, scenes, helpers and automations, restoring
// the helpers' states. Call it once before serving.
func (s *Service) Load(ctx context.Context) error {
	for _, load := range []func(context.Context) error{s.LoadLinks, s.LoadScenes, s.LoadHelpers, s.LoadAutomations} {
		if err := load(ctx); err != nil {
			return err
		}
	}
	return nil
}

// Run applies adapter events, one at a time, until every adapter's event
// channel closes or ctx is cancelled.
func (s *Service) Run(ctx context.Context) error {
	defer s.stopPermitTicker()
	for _, a := range s.ads {
		s.logErr(ctx, s.reconcile(ctx, a))
	}
	type tagged struct {
		ad adapter.Adapter
		ev adapter.Event
	}
	events := make(chan tagged)
	done := make(chan struct{}, len(s.ads))
	for _, a := range s.ads {
		go func() {
			defer func() { done <- struct{}{} }()
			for {
				select {
				case <-ctx.Done():
					return
				case ev, ok := <-a.Events():
					if !ok {
						return
					}
					select {
					case events <- tagged{a, ev}:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}
	for open := len(s.ads); open > 0; {
		select {
		case <-ctx.Done():
			return nil
		case <-done:
			open--
		case t := <-events:
			s.logErr(ctx, s.handle(ctx, t.ad, t.ev))
		}
	}
	return nil
}

func (s *Service) handle(ctx context.Context, ad adapter.Adapter, ev adapter.Event) error {
	switch ev.Kind {
	case adapter.EventDevices:
		return s.reconcile(ctx, ad)
	case adapter.EventState:
		for _, v := range ev.Values {
			if id, ok := s.entityFor(ev.DeviceID, v.Key); ok {
				s.states.Apply(id, v.State, v.Attributes)
			}
		}
	case adapter.EventAvailability:
		s.mu.Lock()
		s.deviceAvail[ev.DeviceID] = ev.Available
		s.mu.Unlock()
		s.refreshAvailability()
		if d, ok := s.Device(ev.DeviceID); ok {
			s.states.Publish(state.Event{Type: EventDeviceUpdated, Data: d})
		}
	case adapter.EventStatus:
		s.onStatus(ad)
	case adapter.EventJoined:
		s.states.Publish(state.Event{Type: EventDeviceJoined, Data: map[string]any{"device_id": ev.DeviceID, "at": ev.At}})
	case adapter.EventLeft:
		s.states.Publish(state.Event{Type: EventDeviceLeft, Data: map[string]any{"device_id": ev.DeviceID, "at": ev.At}})
	case adapter.EventInterview:
		data := map[string]any{"device_id": ev.DeviceID, "result": map[string]string{
			adapter.InterviewPending: "started", adapter.InterviewSuccessful: "successful", adapter.InterviewFailed: "failed",
		}[ev.Interview]}
		if ev.Interview == adapter.InterviewSuccessful {
			data["supported"] = ev.Supported
		}
		s.states.Publish(state.Event{Type: EventDeviceInterviewed, Data: data})
	}
	return nil
}

// reconcile syncs the registry with one adapter's device list (arch §5.5).
func (s *Service) reconcile(ctx context.Context, ad adapter.Adapter) error {
	devices := ad.Devices()
	specs := make([]registry.DeviceSpec, 0, len(devices))
	for _, d := range devices {
		specs = append(specs, toSpec(d))
	}
	ch, err := s.reg.Sync(ctx, ad.Name(), specs)
	if err != nil {
		return err
	}
	for _, id := range ch.Added {
		if d, ok := s.Device(id); ok {
			s.states.Publish(state.Event{Type: EventDeviceAdded, Data: d})
		}
	}
	for _, id := range append(ch.Updated, ch.Removed...) {
		if d, ok := s.Device(id); ok {
			s.states.Publish(state.Event{Type: EventDeviceUpdated, Data: d})
		}
	}
	for _, e := range s.reg.Entities() {
		if e.DeviceID == "" {
			continue // helpers are not the adapter's
		}
		s.mu.Lock()
		isNew := !s.known[e.ID]
		s.known[e.ID] = true
		s.mu.Unlock()
		if isNew {
			s.states.EnsureWith(e.ID, false, capabilities(e.Capabilities))
		}
		s.states.SetAvailable(e.ID, s.available(e))
		if isNew {
			if v, ok := s.Entity(e.ID); ok {
				s.states.Publish(state.Event{Type: EventEntityAdded, EntityID: e.ID, Data: v})
			}
		}
	}
	return nil
}

func toSpec(d adapter.Device) registry.DeviceSpec {
	spec := registry.DeviceSpec{ID: d.ID, Manufacturer: d.Manufacturer, Model: d.Model, Firmware: d.Firmware,
		PowerSource: d.PowerSource, Status: deviceStatus(d), Name: d.Name}
	for _, c := range d.Capabilities {
		caps, _ := json.Marshal(c.Attributes) // maps of JSON values always marshal
		if c.Attributes == nil {
			caps = []byte(`{}`)
		}
		spec.Entities = append(spec.Entities, registry.EntitySpec{Domain: c.Domain, Key: c.Key, Property: c.Key,
			DeviceClass: c.DeviceClass, Capabilities: caps, Label: c.Label, Hidden: c.Hidden})
	}
	return spec
}

func deviceStatus(d adapter.Device) string {
	switch {
	case d.Interview == adapter.InterviewPending:
		return registry.StatusInterviewing
	case d.Interview == adapter.InterviewFailed, !d.Supported:
		return registry.StatusUnsupported
	}
	return registry.StatusReady
}

// entityFor finds the entity of a device capability.
func (s *Service) entityFor(deviceID, key string) (string, bool) {
	for _, id := range s.reg.EntityIDs(deviceID) {
		if e, ok := s.reg.Entity(id); ok && e.Property == key && !e.Missing {
			return id, true
		}
	}
	return "", false
}

// available decides an entity's availability: the adapter is ready, the
// device is on the network and online, and it still reports the entity.
// Entities of no device (helpers) are always available.
func (s *Service) available(e registry.Entity) bool {
	if e.DeviceID == "" {
		return true
	}
	if e.Missing {
		return false
	}
	d, ok := s.reg.Device(e.DeviceID)
	if !ok || d.Status == registry.StatusRemoved || !s.adapterReady(d.Adapter) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	online, reported := s.deviceAvail[e.DeviceID]
	return online || !reported
}

func (s *Service) refreshAvailability() {
	for _, e := range s.reg.Entities() {
		s.states.SetAvailable(e.ID, s.available(e))
	}
}

func (s *Service) onStatus(ad adapter.Adapter) {
	st := ad.Status()
	s.refreshAvailability()
	data := map[string]any{"adapter": ad.Name(), "status": st.State}
	if st.Reason != "" {
		data["reason"] = st.Reason
	}
	s.states.Publish(state.Event{Type: EventAdapterStatus, Data: data})
	s.publishPermit(s.permitStatus())
}

// adapterNamed returns the adapter with that name, or nil if none is wired.
func (s *Service) adapterNamed(name string) adapter.Adapter {
	for _, a := range s.ads {
		if a.Name() == name {
			return a
		}
	}
	return nil
}

// adapterReady reports whether the named adapter is wired and ready.
func (s *Service) adapterReady(name string) bool {
	a := s.adapterNamed(name)
	return a != nil && a.Status().State == adapter.StatusReady
}

// notReady is the error for a command that needs an adapter that isn't ready.
func notReady(name string, err error) *Error {
	return &Error{Code: CodeAdapterUnavailable, Detail: "the " + adapterLabel(name) + " adapter is not ready", Err: err}
}

// permitStatus merges pairing across the adapters: open while any adapter
// is open, until the latest of them closes.
func (s *Service) permitStatus() adapter.Status {
	var out adapter.Status
	for _, a := range s.ads {
		st := a.Status()
		if st.PermitJoin {
			out.PermitJoin = true
			if st.PermitJoinUntil.After(out.PermitJoinUntil) {
				out.PermitJoinUntil = st.PermitJoinUntil
			}
		}
	}
	return out
}

// AdapterStatus is one adapter's name and status (GET /adapters).
type AdapterStatus struct {
	Name string
	adapter.Status
	// Credential is nil for an adapter that needs none, else whether one
	// is set.
	Credential *bool
}

// Adapters returns the status of every wired adapter, the primary first.
func (s *Service) Adapters() []AdapterStatus {
	out := make([]AdapterStatus, 0, len(s.ads))
	for _, a := range s.ads {
		st := AdapterStatus{Name: a.Name(), Status: a.Status()}
		if c, ok := a.(adapter.Credentialed); ok {
			set := c.HasCredential()
			st.Credential = &set
		}
		out = append(out, st)
	}
	return out
}

// publishPermit sends a permit_join event now and every 5 s while open.
func (s *Service) publishPermit(st adapter.Status) {
	s.stopPermitTicker()
	remaining := 0
	if st.PermitJoin && !st.PermitJoinUntil.IsZero() {
		remaining = max(0, int(st.PermitJoinUntil.Sub(s.clk.Now()).Round(time.Second)/time.Second))
	}
	var until any
	if st.PermitJoin {
		until = st.PermitJoinUntil
	}
	s.states.Publish(state.Event{Type: EventPermitJoin, Data: map[string]any{"open": st.PermitJoin, "remaining": remaining, "until": until}})
	if remaining > 0 {
		s.mu.Lock()
		s.permit = s.clk.AfterFunc(permitTick, func() { s.publishPermit(s.permitStatus()) })
		s.mu.Unlock()
	}
}

func (s *Service) stopPermitTicker() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.permit != nil {
		s.permit.Stop()
		s.permit = nil
	}
}

// Entity is an entity with its state (entity-model §2).
type Entity struct {
	registry.Entity
	State       any
	Attributes  map[string]any
	Available   bool
	LastChanged time.Time
	LastUpdated time.Time
}

// Device is a device as the API shows it.
type Device struct {
	registry.Device
	Available bool
	EntityIDs []string
}

// EntityFilter selects entities (GET /entities).
type EntityFilter struct {
	AreaID, Domain, DeviceID string
	Favorite                 *bool
	IncludeHidden            bool
	IDs                      []string
}

func (f EntityFilter) match(e registry.Entity) bool {
	return (f.AreaID == "" || e.AreaID == f.AreaID) && (f.Domain == "" || e.Domain == f.Domain) &&
		(f.DeviceID == "" || e.DeviceID == f.DeviceID) && (f.Favorite == nil || e.Favorite == *f.Favorite) &&
		(f.IncludeHidden || !e.Hidden) && (len(f.IDs) == 0 || slices.Contains(f.IDs, e.ID))
}

// Areas returns every area.
func (s *Service) Areas() []registry.Area { return s.reg.Areas() }

// Entities returns the entities matching f, with their states.
func (s *Service) Entities(f EntityFilter) []Entity {
	var out []Entity
	for _, e := range s.reg.Entities() {
		if f.match(e) {
			out = append(out, s.view(e))
		}
	}
	return out
}

// Entity returns one entity with its state.
func (s *Service) Entity(id string) (Entity, bool) {
	e, ok := s.reg.Entity(id)
	if !ok {
		return Entity{}, false
	}
	return s.view(e), true
}

func (s *Service) view(e registry.Entity) Entity {
	st, _ := s.states.Get(e.ID)
	return Entity{Entity: e, State: st.State, Attributes: st.Attributes, Available: st.Available,
		LastChanged: st.LastChanged, LastUpdated: st.LastUpdated}
}

// States returns the states of ids, or of all entities.
func (s *Service) States(ids []string) []state.State { return s.states.List(ids...) }

// Devices returns the devices with the given status and area ("" = any).
func (s *Service) Devices(status, areaID string) []Device {
	var out []Device
	for _, d := range s.reg.Devices() {
		if (status == "" || d.Status == status) && (areaID == "" || d.AreaID == areaID) {
			out = append(out, s.deviceView(d))
		}
	}
	return out
}

// Device returns one device.
func (s *Service) Device(id string) (Device, bool) {
	d, ok := s.reg.Device(id)
	if !ok {
		return Device{}, false
	}
	return s.deviceView(d), true
}

func (s *Service) deviceView(d registry.Device) Device {
	s.mu.Lock()
	online, reported := s.deviceAvail[d.ID]
	s.mu.Unlock()
	avail := d.Status != registry.StatusRemoved && s.adapterReady(d.Adapter) && (online || !reported)
	return Device{Device: d, Available: avail, EntityIDs: s.reg.EntityIDs(d.ID)}
}

// Zigbee returns the primary adapter's status.
func (s *Service) Zigbee() adapter.Status { return s.ad.Status() }

// SubscribeStates returns a snapshot of the entities matching f and a
// subscription to their later changes (ws-protocol §3.1).
func (s *Service) SubscribeStates(size int, f EntityFilter, areaIDs, domains []string) ([]Entity, *state.Sub) {
	match := func(id string) bool {
		e, ok := s.reg.Entity(id)
		return ok && (len(f.IDs) == 0 || slices.Contains(f.IDs, id)) &&
			(len(areaIDs) == 0 || slices.Contains(areaIDs, e.AreaID)) &&
			(len(domains) == 0 || slices.Contains(domains, e.Domain))
	}
	states, sub := s.states.Subscribe(size, func(ev state.Event) bool {
		switch ev.Type {
		case state.EventStateChanged, EventEntityAdded, EventEntityUpdated:
			return match(ev.EntityID)
		case EventEntityRemoved: // no longer in the registry
			domain, _, _ := strings.Cut(ev.EntityID, ".")
			return (len(f.IDs) == 0 || slices.Contains(f.IDs, ev.EntityID)) &&
				(len(domains) == 0 || slices.Contains(domains, domain))
		}
		return false
	})
	out := make([]Entity, 0, len(states))
	for _, st := range states {
		if e, ok := s.reg.Entity(st.EntityID); ok && match(e.ID) {
			out = append(out, Entity{Entity: e, State: st.State, Attributes: st.Attributes, Available: st.Available,
				LastChanged: st.LastChanged, LastUpdated: st.LastUpdated})
		}
	}
	return out, sub
}

// SubscribeEvents subscribes to the event types of topics (ws-protocol §3.2).
// Topics it doesn't know are returned as ignored.
func (s *Service) SubscribeEvents(ctx context.Context, size int, topics []string) (*state.Sub, []string, error) {
	types := map[string]bool{}
	var ignored []string
	for _, t := range topics {
		evs, ok := Topics[t]
		if !ok {
			ignored = append(ignored, t)
			continue
		}
		if t == "zigbee" || t == "remote" {
			if err := requireAdmin(ctx); err != nil {
				return nil, nil, err
			}
		}
		for _, e := range evs {
			types[e] = true
		}
	}
	return s.states.Watch(size, func(ev state.Event) bool { return types[ev.Type] }), ignored, nil
}

// SubscribeAll subscribes to every event; automations use it.
func (s *Service) SubscribeAll(size int) *state.Sub {
	return s.states.Watch(size, nil)
}

// capabilities decodes an entity's static attributes.
func capabilities(raw json.RawMessage) map[string]any {
	m := map[string]any{}
	_ = json.Unmarshal(raw, &m) // stored JSON is always an object
	return m
}

// logErr logs a failed registry write. Reconciliation runs again on the
// next device list, so the core keeps going.
func (s *Service) logErr(ctx context.Context, err error) {
	if err != nil && ctx.Err() == nil {
		s.log.Error("reconcile failed", "err", err)
	}
}
