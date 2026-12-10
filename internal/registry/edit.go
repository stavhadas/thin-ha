package registry

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/stavhadas/thin-ha/internal/store"
)

// Errors of the editing operations.
var (
	ErrNotFound     = errors.New("registry: not found")
	ErrUnknownArea  = errors.New("registry: unknown area")
	ErrInvalidOrder = errors.New("registry: the order must list every area exactly once")
	ErrIDTaken      = errors.New("registry: a device entity has that ID")
)

// DevicePatch changes a device's user fields; nil fields are kept.
// AreaID "" means unassigned.
type DevicePatch struct {
	Name   *string
	AreaID *string
}

// EntityPatch changes an entity's user fields; nil fields are kept.
// AreaID "" means "follow the device's area"; Icon "" means no icon.
type EntityPatch struct {
	Name     *string
	AreaID   *string
	Icon     *string
	Hidden   *bool
	Favorite *bool
}

// CreateArea adds an area with the given ID at the end of the order.
func (r *Registry) CreateArea(ctx context.Context, id, name string) (Area, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := Area{ID: id, Name: truncate(name), Order: len(r.areas)}
	if err := r.db.InsertArea(ctx, store.AreaRow{ID: a.ID, Name: a.Name, Sort: a.Order}); err != nil {
		return Area{}, err
	}
	r.areas = append(r.areas, a)
	return a, nil
}

// Area returns one area.
func (r *Registry) Area(id string) (Area, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	i := r.areaIndex(id)
	if i < 0 {
		return Area{}, false
	}
	return r.areas[i], true
}

// RenameArea changes an area's name.
func (r *Registry) RenameArea(ctx context.Context, id, name string) (Area, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.areaIndex(id)
	if i < 0 {
		return Area{}, ErrNotFound
	}
	name = truncate(name)
	if err := r.db.RenameArea(ctx, id, name); err != nil {
		return Area{}, err
	}
	r.areas[i].Name = name
	return r.areas[i], nil
}

// SetAreaOrder sets the display order; ids must list every area once.
func (r *Registry) SetAreaOrder(ctx context.Context, ids []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(ids) != len(r.areas) {
		return ErrInvalidOrder
	}
	next := make([]Area, 0, len(ids))
	for i, id := range ids {
		j := r.areaIndex(id)
		if j < 0 || slices.Contains(ids[:i], id) {
			return ErrInvalidOrder
		}
		a := r.areas[j]
		a.Order = i
		next = append(next, a)
	}
	if err := r.db.SetAreaOrder(ctx, ids); err != nil {
		return err
	}
	r.areas = next
	return nil
}

// DeleteArea deletes an area; its devices and entities become unassigned.
func (r *Registry) DeleteArea(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.areaIndex(id)
	if i < 0 {
		return ErrNotFound
	}
	if err := r.db.DeleteArea(ctx, id); err != nil {
		return err
	}
	r.areas = slices.Delete(r.areas, i, i+1)
	for k, d := range r.devices {
		if d.AreaID == id {
			d.AreaID = ""
			r.devices[k] = d
		}
	}
	for k, e := range r.entities {
		if e.AreaID == id {
			e.AreaID = ""
			r.entities[k] = e
		}
	}
	return nil
}

// UpdateDevice applies p to a device. Entities that follow the device's
// area move with it. Entity names that start with the old device name get
// the new one ("0x… Left" becomes "Hall Left"); other names are the user's
// and stay. It returns the IDs of the entities whose name changed.
func (r *Registry) UpdateDevice(ctx context.Context, id string, p DevicePatch) (Device, []string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.devices[id]
	if !ok {
		return Device{}, nil, ErrNotFound
	}
	old := d.Name
	if p.Name != nil {
		d.Name = truncate(*p.Name)
	}
	if p.AreaID != nil {
		if *p.AreaID != "" && r.areaIndex(*p.AreaID) < 0 {
			return Device{}, nil, ErrUnknownArea
		}
		d.AreaID = *p.AreaID
	}
	var renamed []Entity
	if d.Name != old {
		for _, e := range r.entities {
			if e.DeviceID == id && (e.Name == old || strings.HasPrefix(e.Name, old+" ")) {
				e.Name = truncate(d.Name + strings.TrimPrefix(e.Name, old))
				renamed = append(renamed, e)
			}
		}
	}
	rows := make([]store.EntityRow, 0, len(renamed))
	for _, e := range renamed {
		rows = append(rows, toEntityRow(e))
	}
	if err := r.db.UpdateDevice(ctx, id, d.Name, d.AreaID, rows...); err != nil {
		return Device{}, nil, err
	}
	var ids []string
	for _, e := range renamed {
		r.entities[e.ID] = e
		ids = append(ids, e.ID)
	}
	r.devices[id] = d
	slices.Sort(ids)
	return d, ids, nil
}

// UpdateEntity applies p to an entity and returns it with its area resolved.
// The entity ID never changes (FR-11).
func (r *Registry) UpdateEntity(ctx context.Context, id string, p EntityPatch) (Entity, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entities[id]
	if !ok {
		return Entity{}, ErrNotFound
	}
	if p.AreaID != nil && *p.AreaID != "" && r.areaIndex(*p.AreaID) < 0 {
		return Entity{}, ErrUnknownArea
	}
	set(&e.Name, p.Name)
	set(&e.AreaID, p.AreaID)
	set(&e.Icon, p.Icon)
	set(&e.Hidden, p.Hidden)
	set(&e.Favorite, p.Favorite)
	e.Name = truncate(e.Name)
	if err := r.db.UpdateEntity(ctx, toEntityRow(e)); err != nil {
		return Entity{}, err
	}
	r.entities[id] = e
	return r.resolve(e), nil
}

// RemoveDevice deletes a device and its entities. They come back as new if
// the device is paired again (FR-04).
func (r *Registry) RemoveDevice(ctx context.Context, id string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.devices[id]; !ok {
		return nil, ErrNotFound
	}
	if err := r.db.DeleteDevice(ctx, id); err != nil {
		return nil, err
	}
	delete(r.devices, id)
	var removed []string
	for k, e := range r.entities {
		if e.DeviceID == id {
			delete(r.entities, k)
			removed = append(removed, k)
		}
	}
	slices.Sort(removed)
	return removed, nil
}

func (r *Registry) areaIndex(id string) int {
	return slices.IndexFunc(r.areas, func(a Area) bool { return a.ID == id })
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

// AddLocalEntity adds or renames an entity that belongs to no device, such
// as a helper's (rule-format §8). Its ID is the caller's.
func (r *Registry) AddLocalEntity(ctx context.Context, e Entity) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cur, ok := r.entities[e.ID]; ok && cur.DeviceID != "" {
		return ErrIDTaken
	}
	e.DeviceID, e.Missing, e.Name = "", false, truncate(e.Name)
	if len(e.Capabilities) == 0 {
		e.Capabilities = json.RawMessage(`{}`)
	}
	if cur, ok := r.entities[e.ID]; ok { // keep the user's settings
		e.AreaID, e.Icon, e.Hidden, e.Favorite = cur.AreaID, cur.Icon, cur.Hidden, cur.Favorite
	}
	if err := r.db.SaveLocalEntity(ctx, toEntityRow(e)); err != nil {
		return err
	}
	r.entities[e.ID] = e
	return nil
}

// RemoveLocalEntity deletes an entity that belongs to no device.
func (r *Registry) RemoveLocalEntity(ctx context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entities[id]
	if !ok || e.DeviceID != "" {
		return ErrNotFound
	}
	if err := r.db.DeleteLocalEntity(ctx, id); err != nil {
		return err
	}
	delete(r.entities, id)
	return nil
}
