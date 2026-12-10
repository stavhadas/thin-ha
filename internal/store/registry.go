package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// AreaRow is one row of areas.
type AreaRow struct {
	ID   string
	Name string
	Sort int
}

// DeviceRow is one row of devices. Empty strings are stored as NULL for the
// nullable columns (area_id, manufacturer, model, firmware).
type DeviceRow struct {
	ID, Adapter, Name, AreaID     string
	Manufacturer, Model, Firmware string
	PowerSource, Status           string
}

// EntityRow is one row of entities. Empty strings are stored as NULL for the
// nullable columns (device_id, area_id, icon, device_class).
type EntityRow struct {
	ID, DeviceID, Domain, Property, Name string
	AreaID, Icon, DeviceClass            string
	Hidden, Favorite                     bool
	Capabilities                         json.RawMessage
}

// Areas returns every area in display order.
func (db *DB) Areas(ctx context.Context) ([]AreaRow, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT id, name, sort FROM areas ORDER BY sort, name`)
	if err != nil {
		return nil, fmt.Errorf("listing areas: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []AreaRow
	for rows.Next() {
		var a AreaRow
		if err := rows.Scan(&a.ID, &a.Name, &a.Sort); err != nil {
			return nil, fmt.Errorf("listing areas: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Devices returns every device, ordered by ID.
func (db *DB) Devices(ctx context.Context) ([]DeviceRow, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT id, adapter, name, area_id, manufacturer, model, firmware, power_source, status
		FROM devices ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("listing devices: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []DeviceRow
	for rows.Next() {
		var d DeviceRow
		var area, man, model, fw sql.NullString
		if err := rows.Scan(&d.ID, &d.Adapter, &d.Name, &area, &man, &model, &fw, &d.PowerSource, &d.Status); err != nil {
			return nil, fmt.Errorf("listing devices: %w", err)
		}
		d.AreaID, d.Manufacturer, d.Model, d.Firmware = area.String, man.String, model.String, fw.String
		out = append(out, d)
	}
	return out, rows.Err()
}

// Entities returns every entity, ordered by ID.
func (db *DB) Entities(ctx context.Context) ([]EntityRow, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT id, device_id, domain, property, name, area_id, icon,
		hidden, favorite, device_class, capabilities FROM entities ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("listing entities: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []EntityRow
	for rows.Next() {
		var e EntityRow
		var dev, area, icon, class sql.NullString
		var caps string
		if err := rows.Scan(&e.ID, &dev, &e.Domain, &e.Property, &e.Name, &area, &icon,
			&e.Hidden, &e.Favorite, &class, &caps); err != nil {
			return nil, fmt.Errorf("listing entities: %w", err)
		}
		e.DeviceID, e.AreaID, e.Icon, e.DeviceClass = dev.String, area.String, icon.String, class.String
		e.Capabilities = json.RawMessage(caps)
		out = append(out, e)
	}
	return out, rows.Err()
}

// SaveDevice inserts or updates a device and its entities in one transaction.
//
// On update only the adapter-owned fields change: for a device manufacturer,
// model, firmware, power source and status; for an entity domain, device
// class and capabilities. Names, areas, icons and flags set by the user are
// kept. On insert every field is written.
func (db *DB) SaveDevice(ctx context.Context, d DeviceRow, entities []EntityRow) error {
	return db.tx(ctx, func(t *sql.Tx) error {
		_, err := t.ExecContext(ctx, `INSERT INTO devices
			(id, adapter, name, area_id, manufacturer, model, firmware, power_source, status)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET manufacturer = excluded.manufacturer, model = excluded.model,
				firmware = excluded.firmware, power_source = excluded.power_source, status = excluded.status`,
			d.ID, d.Adapter, d.Name, null(d.AreaID), null(d.Manufacturer), null(d.Model), null(d.Firmware), d.PowerSource, d.Status)
		if err != nil {
			return fmt.Errorf("saving device %s: %w", d.ID, err)
		}
		for _, e := range entities {
			caps := e.Capabilities
			if len(caps) == 0 {
				caps = json.RawMessage(`{}`)
			}
			_, err := t.ExecContext(ctx, `INSERT INTO entities
				(id, device_id, domain, property, name, area_id, icon, hidden, favorite, device_class, capabilities)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET domain = excluded.domain, device_class = excluded.device_class,
					capabilities = excluded.capabilities`,
				e.ID, null(e.DeviceID), e.Domain, e.Property, e.Name, null(e.AreaID), null(e.Icon),
				e.Hidden, e.Favorite, null(e.DeviceClass), string(caps))
			if err != nil {
				return fmt.Errorf("saving entity %s: %w", e.ID, err)
			}
		}
		return nil
	})
}

// SetDeviceStatus changes a device's status.
func (db *DB) SetDeviceStatus(ctx context.Context, id, status string) error {
	return db.tx(ctx, func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, `UPDATE devices SET status = ? WHERE id = ?`, status, id); err != nil {
			return fmt.Errorf("setting status of %s: %w", id, err)
		}
		return nil
	})
}

// null maps "" to SQL NULL.
func null(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// SaveLocalEntity inserts or updates an entity that belongs to no device,
// such as a helper's. On update only its name and capabilities change.
func (db *DB) SaveLocalEntity(ctx context.Context, e EntityRow) error {
	caps := e.Capabilities
	if len(caps) == 0 {
		caps = json.RawMessage(`{}`)
	}
	return db.exec(ctx, "saving entity "+e.ID, `INSERT INTO entities
		(id, device_id, domain, property, name, area_id, icon, hidden, favorite, device_class, capabilities)
		VALUES (?, NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, capabilities = excluded.capabilities`,
		e.ID, e.Domain, e.Property, e.Name, null(e.AreaID), null(e.Icon), e.Hidden, e.Favorite, null(e.DeviceClass), string(caps))
}

// DeleteLocalEntity deletes an entity that belongs to no device.
func (db *DB) DeleteLocalEntity(ctx context.Context, id string) error {
	return db.exec(ctx, "deleting entity "+id, `DELETE FROM entities WHERE id = ? AND device_id IS NULL`, id)
}
