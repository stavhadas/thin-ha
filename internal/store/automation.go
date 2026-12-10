package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// DocKind names a table of versioned documents: automations, scenes or links.
type DocKind struct {
	what                  string
	list, put, del, count string
}

// The document tables. Their queries are constants (no SQL is built at run time).
var (
	Automations = DocKind{
		what:  "automation",
		list:  `SELECT id, rule, rule_version, created_at, updated_at FROM automations ORDER BY id`,
		put:   `INSERT INTO automations (id, rule, rule_version, created_at, updated_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT (id) DO UPDATE SET rule = excluded.rule, rule_version = excluded.rule_version, updated_at = excluded.updated_at`,
		del:   `DELETE FROM automations WHERE id = ?`,
		count: `SELECT count(*) FROM automations`,
	}
	Links = DocKind{
		what:  "link",
		list:  `SELECT id, link, link_version, created_at, updated_at FROM links ORDER BY id`,
		put:   `INSERT INTO links (id, link, link_version, created_at, updated_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT (id) DO UPDATE SET link = excluded.link, link_version = excluded.link_version, updated_at = excluded.updated_at`,
		del:   `DELETE FROM links WHERE id = ?`,
		count: `SELECT count(*) FROM links`,
	}
	Scenes = DocKind{
		what:  "scene",
		list:  `SELECT id, scene, scene_version, created_at, updated_at FROM scenes ORDER BY id`,
		put:   `INSERT INTO scenes (id, scene, scene_version, created_at, updated_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT (id) DO UPDATE SET scene = excluded.scene, scene_version = excluded.scene_version, updated_at = excluded.updated_at`,
		del:   `DELETE FROM scenes WHERE id = ?`,
		count: `SELECT count(*) FROM scenes`,
	}
)

// DocRow is one stored automation or scene.
type DocRow struct {
	ID      string
	Doc     json.RawMessage
	Version int
	Created time.Time
	Updated time.Time // Created is kept when a row is replaced
}

// Docs returns every row of a document table, by ID.
func (db *DB) Docs(ctx context.Context, k DocKind) ([]DocRow, error) {
	rows, err := db.sql.QueryContext(ctx, k.list)
	if err != nil {
		return nil, fmt.Errorf("listing %ss: %w", k.what, err)
	}
	defer func() { _ = rows.Close() }()
	var out []DocRow
	for rows.Next() {
		var r DocRow
		var doc string
		var created, updated int64
		if err := rows.Scan(&r.ID, &doc, &r.Version, &created, &updated); err != nil {
			return nil, fmt.Errorf("listing %ss: %w", k.what, err)
		}
		r.Doc, r.Created, r.Updated = json.RawMessage(doc), time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// PutDoc inserts or replaces a document.
func (db *DB) PutDoc(ctx context.Context, k DocKind, r DocRow) error {
	return db.exec(ctx, "saving "+k.what+" "+r.ID, k.put,
		r.ID, string(r.Doc), r.Version, r.Created.UnixMilli(), r.Updated.UnixMilli())
}

// DeleteDoc deletes a document. Deleting an automation deletes its trace.
func (db *DB) DeleteDoc(ctx context.Context, k DocKind, id string) error {
	return db.exec(ctx, "deleting "+k.what+" "+id, k.del, id)
}

// CountDocs returns the number of rows in a document table.
func (db *DB) CountDocs(ctx context.Context, k DocKind) (int, error) {
	var n int
	if err := db.sql.QueryRowContext(ctx, k.count).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting %ss: %w", k.what, err)
	}
	return n, nil
}

// HelperRow is one helper: its document and its last state.
type HelperRow struct {
	EntityID string
	Config   json.RawMessage
	State    json.RawMessage // nil if never saved
	Created  time.Time
	Updated  time.Time
}

// Helpers returns every helper, by entity ID.
func (db *DB) Helpers(ctx context.Context) ([]HelperRow, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT entity_id, config, state, created_at, updated_at FROM helpers ORDER BY entity_id`)
	if err != nil {
		return nil, fmt.Errorf("listing helpers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []HelperRow
	for rows.Next() {
		var r HelperRow
		var cfg string
		var st sql.NullString
		var created, updated int64
		if err := rows.Scan(&r.EntityID, &cfg, &st, &created, &updated); err != nil {
			return nil, fmt.Errorf("listing helpers: %w", err)
		}
		r.Config, r.Created, r.Updated = json.RawMessage(cfg), time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
		if st.Valid {
			r.State = json.RawMessage(st.String)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PutHelper inserts a helper or replaces its document; its state is kept.
func (db *DB) PutHelper(ctx context.Context, r HelperRow) error {
	return db.exec(ctx, "saving helper "+r.EntityID,
		`INSERT INTO helpers (entity_id, config, created_at, updated_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT (entity_id) DO UPDATE SET config = excluded.config, updated_at = excluded.updated_at`,
		r.EntityID, string(r.Config), r.Created.UnixMilli(), r.Updated.UnixMilli())
}

// SetHelperState saves a helper's state, for restore after a restart.
func (db *DB) SetHelperState(ctx context.Context, entityID string, state json.RawMessage) error {
	return db.exec(ctx, "saving helper state "+entityID,
		`UPDATE helpers SET state = ? WHERE entity_id = ?`, string(state), entityID)
}

// DeleteHelper deletes a helper and its pending timers.
func (db *DB) DeleteHelper(ctx context.Context, entityID string) error {
	return db.tx(ctx, func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, `DELETE FROM pending_timers WHERE owner = ?`, entityID); err != nil {
			return fmt.Errorf("deleting helper %s: %w", entityID, err)
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM helpers WHERE entity_id = ?`, entityID); err != nil {
			return fmt.Errorf("deleting helper %s: %w", entityID, err)
		}
		return nil
	})
}

// TimerRow is a pending timer that must survive a restart (arch §7.3).
type TimerRow struct {
	ID      string
	Kind    string // delay, wait, for, timer
	Owner   string // the automation or helper it belongs to
	FireAt  time.Time
	Payload json.RawMessage
}

// PendingTimers returns every pending timer, soonest first.
func (db *DB) PendingTimers(ctx context.Context) ([]TimerRow, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT id, kind, owner, fire_at, payload FROM pending_timers ORDER BY fire_at, id`)
	if err != nil {
		return nil, fmt.Errorf("listing timers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []TimerRow
	for rows.Next() {
		var r TimerRow
		var at int64
		var p string
		if err := rows.Scan(&r.ID, &r.Kind, &r.Owner, &at, &p); err != nil {
			return nil, fmt.Errorf("listing timers: %w", err)
		}
		r.FireAt, r.Payload = time.UnixMilli(at).UTC(), json.RawMessage(p)
		out = append(out, r)
	}
	return out, rows.Err()
}

// PutTimer saves a pending timer, replacing one with the same ID.
func (db *DB) PutTimer(ctx context.Context, r TimerRow) error {
	payload := string(r.Payload)
	if payload == "" {
		payload = "{}"
	}
	return db.exec(ctx, "saving timer "+r.ID,
		`INSERT INTO pending_timers (id, kind, owner, fire_at, payload) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (id) DO UPDATE SET kind = excluded.kind, owner = excluded.owner, fire_at = excluded.fire_at, payload = excluded.payload`,
		r.ID, r.Kind, r.Owner, r.FireAt.UnixMilli(), payload)
}

// DeleteTimer deletes a pending timer; an unknown ID is not an error.
func (db *DB) DeleteTimer(ctx context.Context, id string) error {
	return db.exec(ctx, "deleting timer "+id, `DELETE FROM pending_timers WHERE id = ?`, id)
}

// DeleteTimersOf deletes every pending timer of an owner.
func (db *DB) DeleteTimersOf(ctx context.Context, owner string) error {
	return db.exec(ctx, "deleting timers of "+owner, `DELETE FROM pending_timers WHERE owner = ?`, owner)
}

// Traces returns the last trace of every automation that has run.
func (db *DB) Traces(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT automation_id, trace FROM traces`)
	if err != nil {
		return nil, fmt.Errorf("listing traces: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]json.RawMessage{}
	for rows.Next() {
		var id, tr string
		if err := rows.Scan(&id, &tr); err != nil {
			return nil, fmt.Errorf("listing traces: %w", err)
		}
		out[id] = json.RawMessage(tr)
	}
	return out, rows.Err()
}

// PutTrace replaces an automation's last trace (one write per run, arch §7.4).
func (db *DB) PutTrace(ctx context.Context, automationID string, trace json.RawMessage) error {
	return db.exec(ctx, "saving trace of "+automationID,
		`INSERT INTO traces (automation_id, trace) VALUES (?, ?)
		 ON CONFLICT (automation_id) DO UPDATE SET trace = excluded.trace`,
		automationID, string(trace))
}

// NotificationRow is one inbox notification.
type NotificationRow struct {
	ID         string // ntf_<ULID>; IDs sort in time order
	At         time.Time
	Title      string
	Message    string
	Read       bool
	SourceKind string
	SourceID   string
}

// NotificationQuery selects notifications, newest first.
type NotificationQuery struct {
	UnreadOnly bool
	Before     string // only IDs before this one (a cursor); "" = from the newest
	Limit      int
}

// InsertNotification adds a notification.
func (db *DB) InsertNotification(ctx context.Context, n NotificationRow) error {
	return db.exec(ctx, "adding notification "+n.ID,
		`INSERT INTO notifications (id, created_at, title, message, read, source_kind, source_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		n.ID, n.At.UnixMilli(), n.Title, n.Message, n.Read, n.SourceKind, n.SourceID)
}

// Notifications returns up to q.Limit notifications, newest first, and the
// number of unread ones.
func (db *DB) Notifications(ctx context.Context, q NotificationQuery) ([]NotificationRow, int, error) {
	before := q.Before
	if before == "" {
		before = "~" // sorts after every ID
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT id, created_at, title, message, read, source_kind, source_id
		FROM notifications WHERE id < ? AND (? = 0 OR read = 0) ORDER BY id DESC LIMIT ?`,
		before, q.UnreadOnly, q.Limit)
	if err != nil {
		return nil, 0, fmt.Errorf("listing notifications: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []NotificationRow
	for rows.Next() {
		var n NotificationRow
		var at int64
		if err := rows.Scan(&n.ID, &at, &n.Title, &n.Message, &n.Read, &n.SourceKind, &n.SourceID); err != nil {
			return nil, 0, fmt.Errorf("listing notifications: %w", err)
		}
		n.At = time.UnixMilli(at).UTC()
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("listing notifications: %w", err)
	}
	var unread int
	if err := db.sql.QueryRowContext(ctx, `SELECT count(*) FROM notifications WHERE read = 0`).Scan(&unread); err != nil {
		return nil, 0, fmt.Errorf("counting notifications: %w", err)
	}
	return out, unread, nil
}

// Notification returns one notification.
func (db *DB) Notification(ctx context.Context, id string) (NotificationRow, bool, error) {
	var n NotificationRow
	var at int64
	err := db.sql.QueryRowContext(ctx, `SELECT id, created_at, title, message, read, source_kind, source_id
		FROM notifications WHERE id = ?`, id).Scan(&n.ID, &at, &n.Title, &n.Message, &n.Read, &n.SourceKind, &n.SourceID)
	if errors.Is(err, sql.ErrNoRows) {
		return n, false, nil
	}
	if err != nil {
		return n, false, fmt.Errorf("reading notification %s: %w", id, err)
	}
	n.At = time.UnixMilli(at).UTC()
	return n, true, nil
}

// SetNotificationRead marks one notification read or unread.
func (db *DB) SetNotificationRead(ctx context.Context, id string, read bool) error {
	return db.exec(ctx, "marking notification "+id, `UPDATE notifications SET read = ? WHERE id = ?`, read, id)
}

// MarkAllNotificationsRead marks every notification read.
func (db *DB) MarkAllNotificationsRead(ctx context.Context) error {
	return db.exec(ctx, "marking notifications", `UPDATE notifications SET read = 1 WHERE read = 0`)
}

// DeleteNotification deletes one notification.
func (db *DB) DeleteNotification(ctx context.Context, id string) error {
	return db.exec(ctx, "deleting notification "+id, `DELETE FROM notifications WHERE id = ?`, id)
}

// PurgeNotifications keeps the newest keep notifications and deletes the
// rest (arch §6.3).
func (db *DB) PurgeNotifications(ctx context.Context, keep int) error {
	return db.exec(ctx, "purging notifications",
		`DELETE FROM notifications WHERE id NOT IN (SELECT id FROM notifications ORDER BY id DESC LIMIT ?)`, keep)
}
