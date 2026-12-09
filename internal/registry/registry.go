// Package registry owns areas, devices and entities: creation, naming, area
// assignment and visibility (FR-04, FR-10–12).
//
// The registry keeps everything in memory and writes through to the store, so
// reads never touch SQLite. Writes happen only when the set of devices or
// their capabilities changes, not on state reports (G-07).
package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/stavhadas/thin-ha/internal/store"
)

// Device statuses (api/openapi.yaml Device.status).
const (
	StatusInterviewing = "interviewing"
	StatusReady        = "ready"
	StatusUnsupported  = "unsupported"
	StatusRemoved      = "removed"
)

// Area groups devices and entities.
type Area struct {
	ID    string
	Name  string
	Order int
}

// Device is a physical device.
type Device struct {
	ID           string
	Adapter      string
	Name         string
	AreaID       string // "" = unassigned
	Manufacturer string
	Model        string
	Firmware     string
	PowerSource  string // mains, battery or unknown
	Status       string
}

// Entity is one controllable or observable part of a device.
type Entity struct {
	ID           string
	DeviceID     string
	Domain       string
	Property     string
	Name         string
	AreaID       string // the entity's own area, or else its device's; "" = unassigned
	Icon         string
	Hidden       bool
	Favorite     bool
	DeviceClass  string
	Capabilities json.RawMessage
	// Missing is true when the device no longer reports this entity
	// (arch §5.5 rule 2). The entity is kept but is unavailable.
	Missing bool
}

// DeviceSpec is what an adapter reports about one device.
type DeviceSpec struct {
	ID           string
	Manufacturer string
	Model        string
	Firmware     string
	PowerSource  string
	Status       string
	// Name is the default name for a new device. Empty means manufacturer
	// and model, or else the ID.
	Name     string
	Entities []EntitySpec
}

// EntitySpec is what an adapter reports about one entity.
type EntitySpec struct {
	Domain       string
	Key          string // the object_id suffix, already normalized
	Property     string // the adapter property it maps
	DeviceClass  string
	Capabilities json.RawMessage
	// Label names the entity in its default name ("Left", "Contact").
	// Empty means the device name alone.
	Label  string
	Hidden bool
}

// Changes says what a Sync changed.
type Changes struct {
	Added   []string // new device IDs
	Updated []string // known devices whose fields or entities changed
	Removed []string // devices newly marked removed
}

// Empty reports whether nothing changed.
func (c Changes) Empty() bool {
	return len(c.Added)+len(c.Updated)+len(c.Removed) == 0
}

// Registry is the in-memory registry. It is safe for concurrent use.
type Registry struct {
	db *store.DB

	mu       sync.RWMutex
	areas    []Area
	devices  map[string]Device
	entities map[string]Entity // own area only; resolved on read
}

// Open loads the registry from db.
func Open(ctx context.Context, db *store.DB) (*Registry, error) {
	r := &Registry{db: db, devices: map[string]Device{}, entities: map[string]Entity{}}
	areas, err := db.Areas(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range areas {
		r.areas = append(r.areas, Area{ID: a.ID, Name: a.Name, Order: a.Sort})
	}
	devices, err := db.Devices(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range devices {
		r.devices[d.ID] = fromDeviceRow(d)
	}
	entities, err := db.Entities(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range entities {
		r.entities[e.ID] = fromEntityRow(e)
	}
	return r, nil
}

// EntityID returns the entity ID for a device entity (entity-model §1.2).
func EntityID(domain, deviceID, key string) string {
	return domain + "." + deviceID + "_" + key
}

var keyRe = regexp.MustCompile(`[^a-z0-9_]+`)

// NormalizeKey turns an adapter property into an object_id suffix.
func NormalizeKey(property string) string {
	return strings.Trim(keyRe.ReplaceAllString(strings.ToLower(property), "_"), "_")
}

// Areas returns every area in display order.
func (r *Registry) Areas() []Area {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.areas)
}

// Devices returns every device, ordered by ID.
func (r *Registry) Devices() []Device {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Device, 0, len(r.devices))
	for _, d := range r.devices {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Device) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// Device returns one device.
func (r *Registry) Device(id string) (Device, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.devices[id]
	return d, ok
}

// Entities returns every entity, ordered by ID, with areas resolved.
func (r *Registry) Entities() []Entity {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Entity, 0, len(r.entities))
	for _, e := range r.entities {
		out = append(out, r.resolve(e))
	}
	slices.SortFunc(out, func(a, b Entity) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// Entity returns one entity with its area resolved.
func (r *Registry) Entity(id string) (Entity, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entities[id]
	if !ok {
		return Entity{}, false
	}
	return r.resolve(e), true
}

// EntityIDs returns the IDs of a device's entities, sorted.
func (r *Registry) EntityIDs(deviceID string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var ids []string
	for _, e := range r.entities {
		if e.DeviceID == deviceID {
			ids = append(ids, e.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

func (r *Registry) resolve(e Entity) Entity {
	if e.AreaID == "" && e.DeviceID != "" {
		e.AreaID = r.devices[e.DeviceID].AreaID
	}
	return e
}

// Sync reconciles the registry with the full device list of one adapter
// (arch §5.5): new devices are created, known ones updated, entities a device
// no longer reports are marked missing, and devices absent from the list are
// marked removed.
func (r *Registry) Sync(ctx context.Context, adapter string, specs []DeviceSpec) (Changes, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var ch Changes
	seen := map[string]bool{}
	for _, s := range specs {
		seen[s.ID] = true
		added, changed, err := r.upsert(ctx, adapter, s)
		if err != nil {
			return ch, err
		}
		switch {
		case added:
			ch.Added = append(ch.Added, s.ID)
		case changed:
			ch.Updated = append(ch.Updated, s.ID)
		}
	}
	for _, id := range sortedKeys(r.devices) {
		d := r.devices[id]
		if d.Adapter != adapter || seen[id] || d.Status == StatusRemoved {
			continue
		}
		if err := r.db.SetDeviceStatus(ctx, id, StatusRemoved); err != nil {
			return ch, err
		}
		d.Status = StatusRemoved
		r.devices[id] = d
		ch.Removed = append(ch.Removed, id)
	}
	return ch, nil
}

// upsert applies one spec. The caller holds r.mu.
func (r *Registry) upsert(ctx context.Context, adapter string, s DeviceSpec) (added, changed bool, err error) {
	old, known := r.devices[s.ID]
	d := old
	if !known {
		d = Device{ID: s.ID, Adapter: adapter, Name: defaultDeviceName(s)}
	}
	d.Manufacturer, d.Model, d.Firmware = s.Manufacturer, s.Model, s.Firmware
	d.PowerSource, d.Status = orDefault(s.PowerSource, "unknown"), orDefault(s.Status, StatusReady)

	reported := map[string]bool{}
	var rows []store.EntityRow
	var next []Entity
	for _, es := range s.Entities {
		id := EntityID(es.Domain, s.ID, es.Key)
		reported[id] = true
		caps := es.Capabilities
		if len(caps) == 0 {
			caps = json.RawMessage(`{}`)
		}
		e, ok := r.entities[id]
		if !ok {
			e = Entity{ID: id, DeviceID: s.ID, Property: es.Property, Name: entityName(d.Name, es.Label), Hidden: es.Hidden}
		}
		before := e
		e.Domain, e.DeviceClass, e.Capabilities, e.Missing = es.Domain, es.DeviceClass, caps, false
		if !ok || !sameEntity(before, e) {
			changed = true
			rows = append(rows, toEntityRow(e))
		}
		next = append(next, e)
	}
	if known && old != d {
		changed = true
	}
	for id, e := range r.entities {
		if e.DeviceID == s.ID && !reported[id] && !e.Missing {
			e.Missing = true
			r.entities[id] = e
			changed = true
		}
	}
	if known && !changed {
		return false, false, nil
	}
	if !known || old != d || len(rows) > 0 {
		if err := r.db.SaveDevice(ctx, toDeviceRow(d), rows); err != nil {
			return false, false, err
		}
	}
	r.devices[d.ID] = d
	for _, e := range next {
		r.entities[e.ID] = e
	}
	return !known, known, nil
}

func sameEntity(a, b Entity) bool {
	return a.Domain == b.Domain && a.DeviceClass == b.DeviceClass && a.Missing == b.Missing &&
		jsonEqual(a.Capabilities, b.Capabilities)
}

func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return string(a) == string(b)
	}
	ax, _ := json.Marshal(x)
	by, _ := json.Marshal(y)
	return string(ax) == string(by)
}

func defaultDeviceName(s DeviceSpec) string {
	name := s.Name
	if name == "" {
		name = strings.TrimSpace(s.Manufacturer + " " + s.Model)
	}
	if name == "" {
		name = s.ID
	}
	return truncate(name)
}

func entityName(device, label string) string {
	if label == "" {
		return truncate(device)
	}
	return truncate(device + " " + label)
}

// truncate keeps a name within the API's 100-character limit.
func truncate(s string) string {
	r := []rune(s)
	if len(r) > 100 {
		return string(r[:100])
	}
	return s
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func fromDeviceRow(d store.DeviceRow) Device {
	return Device{ID: d.ID, Adapter: d.Adapter, Name: d.Name, AreaID: d.AreaID, Manufacturer: d.Manufacturer,
		Model: d.Model, Firmware: d.Firmware, PowerSource: d.PowerSource, Status: d.Status}
}

func toDeviceRow(d Device) store.DeviceRow {
	return store.DeviceRow{ID: d.ID, Adapter: d.Adapter, Name: d.Name, AreaID: d.AreaID, Manufacturer: d.Manufacturer,
		Model: d.Model, Firmware: d.Firmware, PowerSource: d.PowerSource, Status: d.Status}
}

func fromEntityRow(e store.EntityRow) Entity {
	return Entity{ID: e.ID, DeviceID: e.DeviceID, Domain: e.Domain, Property: e.Property, Name: e.Name,
		AreaID: e.AreaID, Icon: e.Icon, Hidden: e.Hidden, Favorite: e.Favorite, DeviceClass: e.DeviceClass,
		Capabilities: e.Capabilities}
}

func toEntityRow(e Entity) store.EntityRow {
	return store.EntityRow{ID: e.ID, DeviceID: e.DeviceID, Domain: e.Domain, Property: e.Property, Name: e.Name,
		AreaID: e.AreaID, Icon: e.Icon, Hidden: e.Hidden, Favorite: e.Favorite, DeviceClass: e.DeviceClass,
		Capabilities: e.Capabilities}
}

// String helps in test failures.
func (c Changes) String() string {
	return fmt.Sprintf("added=%v updated=%v removed=%v", c.Added, c.Updated, c.Removed)
}
