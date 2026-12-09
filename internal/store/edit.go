package store

import (
	"context"
	"database/sql"
	"fmt"
)

// InsertArea adds an area.
func (db *DB) InsertArea(ctx context.Context, a AreaRow) error {
	return db.exec(ctx, "adding area "+a.ID, `INSERT INTO areas (id, name, sort) VALUES (?, ?, ?)`, a.ID, a.Name, a.Sort)
}

// RenameArea changes an area's name.
func (db *DB) RenameArea(ctx context.Context, id, name string) error {
	return db.exec(ctx, "renaming area "+id, `UPDATE areas SET name = ? WHERE id = ?`, name, id)
}

// SetAreaOrder sets sort to each area's position in ids, in one transaction.
func (db *DB) SetAreaOrder(ctx context.Context, ids []string) error {
	return db.tx(ctx, func(t *sql.Tx) error {
		for i, id := range ids {
			if _, err := t.ExecContext(ctx, `UPDATE areas SET sort = ? WHERE id = ?`, i, id); err != nil {
				return fmt.Errorf("ordering areas: %w", err)
			}
		}
		return nil
	})
}

// DeleteArea deletes an area. Devices and entities in it become unassigned
// (ON DELETE SET NULL).
func (db *DB) DeleteArea(ctx context.Context, id string) error {
	return db.exec(ctx, "deleting area "+id, `DELETE FROM areas WHERE id = ?`, id)
}

// UpdateDevice writes a device's user fields: name and area.
func (db *DB) UpdateDevice(ctx context.Context, id, name, areaID string) error {
	return db.exec(ctx, "updating device "+id, `UPDATE devices SET name = ?, area_id = ? WHERE id = ?`, name, null(areaID), id)
}

// UpdateEntity writes an entity's user fields: name, area, icon, hidden and
// favorite.
func (db *DB) UpdateEntity(ctx context.Context, e EntityRow) error {
	return db.exec(ctx, "updating entity "+e.ID,
		`UPDATE entities SET name = ?, area_id = ?, icon = ?, hidden = ?, favorite = ? WHERE id = ?`,
		e.Name, null(e.AreaID), null(e.Icon), e.Hidden, e.Favorite, e.ID)
}

// DeleteDevice deletes a device and its entities in one transaction.
func (db *DB) DeleteDevice(ctx context.Context, id string) error {
	return db.tx(ctx, func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, `DELETE FROM entities WHERE device_id = ?`, id); err != nil {
			return fmt.Errorf("deleting device %s: %w", id, err)
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id); err != nil {
			return fmt.Errorf("deleting device %s: %w", id, err)
		}
		return nil
	})
}

// exec runs one statement in a transaction.
func (db *DB) exec(ctx context.Context, what, query string, args ...any) error {
	return db.tx(ctx, func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		return nil
	})
}
