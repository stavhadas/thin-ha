package service

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/ids"
	"github.com/stavhadas/thin-ha/internal/registry"
	"github.com/stavhadas/thin-ha/internal/state"
)

// Events of metadata changes (ws-protocol §4).
const (
	EventEntityUpdated = "entity_updated"
	EventEntityRemoved = "entity_removed"
	EventDeviceRemoved = "device_removed"
)

// Area returns one area.
func (s *Service) Area(id string) (registry.Area, bool) { return s.reg.Area(id) }

// CreateArea adds an area at the end of the order.
func (s *Service) CreateArea(ctx context.Context, name string) (registry.Area, error) {
	if err := requireAdmin(ctx); err != nil {
		return registry.Area{}, err
	}
	name, err := checkName(name)
	if err != nil {
		return registry.Area{}, err
	}
	a, err := s.reg.CreateArea(ctx, ids.New("area_", s.clk.Now()), name)
	return a, s.wrap(err)
}

// RenameArea renames an area.
func (s *Service) RenameArea(ctx context.Context, id, name string) (registry.Area, error) {
	if err := requireAdmin(ctx); err != nil {
		return registry.Area{}, err
	}
	name, err := checkName(name)
	if err != nil {
		return registry.Area{}, err
	}
	a, err := s.reg.RenameArea(ctx, id, name)
	return a, s.wrap(err)
}

// SetAreaOrder sets the display order of all areas.
func (s *Service) SetAreaOrder(ctx context.Context, order []string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	return s.wrap(s.reg.SetAreaOrder(ctx, order))
}

// DeleteArea deletes an area. Its devices and entities become unassigned,
// and each one gets an updated event.
func (s *Service) DeleteArea(ctx context.Context, id string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	var devices, entities []string
	for _, d := range s.reg.Devices() {
		if d.AreaID == id {
			devices = append(devices, d.ID)
		}
	}
	for _, e := range s.reg.Entities() {
		if e.AreaID == id {
			entities = append(entities, e.ID)
		}
	}
	if err := s.reg.DeleteArea(ctx, id); err != nil {
		return s.wrap(err)
	}
	s.publishDevices(devices...)
	s.publishEntities(entities...)
	return nil
}

// UpdateDevice renames a device or moves it to an area (FR-04).
func (s *Service) UpdateDevice(ctx context.Context, id string, p registry.DevicePatch) (Device, error) {
	if err := requireAdmin(ctx); err != nil {
		return Device{}, err
	}
	if p.Name != nil {
		name, err := checkName(*p.Name)
		if err != nil {
			return Device{}, err
		}
		p.Name = &name
	}
	before, _ := s.reg.Device(id)
	_, renamed, err := s.reg.UpdateDevice(ctx, id, p)
	if err != nil {
		return Device{}, s.wrap(err)
	}
	changed := renamed
	if p.AreaID != nil && *p.AreaID != before.AreaID {
		changed = s.reg.EntityIDs(id) // every entity may have a new resolved area
	}
	s.publishDevices(id)
	s.publishEntities(changed...)
	d, _ := s.Device(id)
	return d, nil
}

// UpdateEntity changes an entity's name, area, icon, hidden or favorite
// flag (FR-11). The ID never changes.
func (s *Service) UpdateEntity(ctx context.Context, id string, p registry.EntityPatch) (Entity, error) {
	if err := requireAdmin(ctx); err != nil {
		return Entity{}, err
	}
	if p.Name != nil {
		name, err := checkName(*p.Name)
		if err != nil {
			return Entity{}, err
		}
		p.Name = &name
	}
	if p.Icon != nil && utf8.RuneCountInString(*p.Icon) > 64 {
		return Entity{}, invalid("/icon", "max_length", "the icon can have at most 64 characters")
	}
	if _, err := s.reg.UpdateEntity(ctx, id, p); err != nil {
		if errors.Is(err, registry.ErrNotFound) {
			return Entity{}, errorf(CodeEntityNotFound, "no such entity")
		}
		return Entity{}, s.wrap(err)
	}
	s.publishEntities(id)
	e, _ := s.Entity(id)
	return e, nil
}

func (s *Service) publishDevices(ids ...string) {
	for _, id := range ids {
		if d, ok := s.Device(id); ok {
			s.states.Publish(state.Event{Type: EventDeviceUpdated, Data: d})
		}
	}
}

func (s *Service) publishEntities(ids ...string) {
	for _, id := range ids {
		if e, ok := s.Entity(id); ok {
			s.states.Publish(state.Event{Type: EventEntityUpdated, EntityID: id, Data: e})
		}
	}
}

// checkName trims a name and checks the 1–100 character limit.
func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > 100 {
		return "", invalid("/name", "length", "the name must have 1 to 100 characters")
	}
	return name, nil
}

// wrap maps registry errors to contract errors.
func (s *Service) wrap(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, registry.ErrNotFound):
		return errorf(CodeNotFound, "not found")
	case errors.Is(err, registry.ErrUnknownArea):
		return invalid("/area_id", "unknown_area", "there is no such area")
	case errors.Is(err, registry.ErrInvalidOrder):
		return invalid("/area_ids", "invalid_order", "the order must list every area exactly once")
	}
	return &Error{Code: CodeInternal, Detail: "saving failed", Err: err}
}

// RemoveDevice asks the device to leave the network, then deletes it and
// its entities (FR-04). A device Zigbee2MQTT no longer knows (status
// removed) is only deleted. With force the device is deleted even if it
// doesn't answer the leave request.
func (s *Service) RemoveDevice(ctx context.Context, id string, force bool) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	d, ok := s.reg.Device(id)
	if !ok {
		return errorf(CodeNotFound, "no such device")
	}
	// A device whose adapter is no longer wired is only deleted.
	if ad := s.adapterNamed(d.Adapter); ad != nil && d.Status != registry.StatusRemoved {
		err := ad.RemoveDevice(ctx, id, force)
		switch {
		case errors.Is(err, adapter.ErrUnavailable):
			return notReady(d.Adapter, err)
		case errors.Is(err, adapter.ErrRejected), errors.Is(err, adapter.ErrTimeout):
			return &Error{Code: CodeDeviceNotResponding, Detail: "the device didn't answer; wake it up, or remove it with force", Err: err}
		case err != nil:
			return &Error{Code: CodeInternal, Detail: "removing the device failed", Err: err}
		}
	}
	gone, err := s.reg.RemoveDevice(ctx, id)
	if errors.Is(err, registry.ErrNotFound) {
		return nil // reconciliation got there first
	}
	if err != nil {
		return s.wrap(err)
	}
	s.mu.Lock()
	delete(s.deviceAvail, id)
	for _, e := range gone {
		delete(s.known, e)
	}
	s.mu.Unlock()
	for _, e := range gone {
		s.states.Remove(e)
		s.states.Publish(state.Event{Type: EventEntityRemoved, EntityID: e, Data: map[string]any{"entity_id": e}})
	}
	s.states.Publish(state.Event{Type: EventDeviceRemoved, Data: map[string]any{"device_id": id}})
	s.linksChanged(gone...)
	s.log.Info("device removed", "device", id, "force", force)
	return nil
}
