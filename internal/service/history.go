package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/stavhadas/thin-ha/internal/history"
	"github.com/stavhadas/thin-ha/internal/store"
)

// HistoryReader reads recorded history (internal/store).
type HistoryReader interface {
	HistoryStates(ctx context.Context, q store.HistoryQuery) ([]store.HistoryState, error)
	HistoryBefore(ctx context.Context, entityIDs []string, t, since time.Time) ([]store.HistoryState, error)
	Logbook(ctx context.Context, q store.LogbookQuery) ([]store.HistoryEvent, error)
}

// HistoryQuery is GET /history. To zero means now.
type HistoryQuery struct {
	EntityIDs []string
	From, To  time.Time
	Limit     int
	Cursor    string
}

// HistoryPoint is one recorded state.
type HistoryPoint struct {
	At         time.Time
	State      any
	Attributes map[string]any
}

// HistorySeries is the points of one entity, oldest first.
type HistorySeries struct {
	EntityID string
	Points   []HistoryPoint
}

// History returns recorded states (FR-51). The first page starts each
// entity with the state it was in at From, if one was recorded before.
// next is "" on the last page.
func (s *Service) History(ctx context.Context, q HistoryQuery) (series []HistorySeries, next string, err error) {
	if s.history == nil {
		return nil, "", errorf(CodeInternal, "history is not available")
	}
	s.flushHistory(ctx)
	if q.To.IsZero() {
		q.To = s.clk.Now().Add(time.Millisecond) // up to and including now
	}
	if !q.To.After(q.From) {
		return nil, "", invalid("/to", "range", "to must be after from")
	}
	sq := store.HistoryQuery{EntityIDs: q.EntityIDs, From: q.From, To: q.To, Limit: q.Limit}
	if q.Cursor != "" {
		pos, ok := decodeCursor(q.Cursor, "h", 2)
		if !ok {
			return nil, "", invalid("/cursor", "cursor", "invalid cursor")
		}
		sq.AfterTS, sq.AfterSeq = pos[0], pos[1]
	}
	index := map[string]int{} // entity ID -> position in series
	for _, id := range q.EntityIDs {
		if _, ok := index[id]; !ok {
			index[id] = len(series)
			series = append(series, HistorySeries{EntityID: id, Points: []HistoryPoint{}})
		}
	}
	add := func(rows []store.HistoryState, at func(store.HistoryState) time.Time) {
		for _, r := range rows {
			if i, ok := index[r.EntityID]; ok {
				series[i].Points = append(series[i].Points, point(r, at(r)))
			}
		}
	}
	if q.Cursor == "" {
		before, err := s.history.HistoryBefore(ctx, q.EntityIDs, q.From, q.From.Add(-history.Lookback))
		if err != nil {
			return nil, "", s.wrap(err)
		}
		add(before, func(store.HistoryState) time.Time { return q.From })
	}
	rows, err := s.history.HistoryStates(ctx, sq)
	if err != nil {
		return nil, "", s.wrap(err)
	}
	add(rows, func(r store.HistoryState) time.Time { return r.At })
	if len(rows) == q.Limit && len(rows) > 0 {
		last := rows[len(rows)-1]
		next = encodeCursor("h", last.At.UnixMilli(), last.Seq)
	}
	return series, next, nil
}

func (s *Service) flushHistory(ctx context.Context) {
	if s.flushH != nil {
		s.flushH(ctx)
	}
}

func point(r store.HistoryState, at time.Time) HistoryPoint {
	p := HistoryPoint{At: at}
	_ = json.Unmarshal(r.State, &p.State)
	if len(r.Attrs) > 0 {
		_ = json.Unmarshal(r.Attrs, &p.Attributes)
	}
	return p
}

// LogbookQuery is GET /logbook. Empty fields don't filter.
type LogbookQuery struct {
	From, To                   time.Time
	AreaID, DeviceID, EntityID string
	Limit                      int
	Cursor                     string
}

// LogbookEntry is one logbook line.
type LogbookEntry struct {
	At       time.Time
	Kind     string
	EntityID string
	DeviceID string
	Message  string
	Data     map[string]any
}

// Logbook returns logbook entries, newest first (FR-52). next is "" on the
// last page.
func (s *Service) Logbook(ctx context.Context, q LogbookQuery) (entries []LogbookEntry, next string, err error) {
	if s.history == nil {
		return nil, "", errorf(CodeInternal, "history is not available")
	}
	s.flushHistory(ctx)
	if !q.From.IsZero() && !q.To.IsZero() && !q.To.After(q.From) {
		return nil, "", invalid("/to", "range", "to must be after from")
	}
	sq := store.LogbookQuery{From: q.From, To: q.To, EntityID: q.EntityID, DeviceID: q.DeviceID, Limit: q.Limit}
	if q.Cursor != "" {
		pos, ok := decodeCursor(q.Cursor, "l", 1)
		if !ok {
			return nil, "", invalid("/cursor", "cursor", "invalid cursor")
		}
		sq.BeforeID = pos[0]
	}
	if q.AreaID != "" {
		sq.Area = true
		for _, e := range s.reg.Entities() {
			if e.AreaID == q.AreaID {
				sq.AreaEntityIDs = append(sq.AreaEntityIDs, e.ID)
			}
		}
		for _, d := range s.reg.Devices() {
			if d.AreaID == q.AreaID {
				sq.AreaDeviceIDs = append(sq.AreaDeviceIDs, d.ID)
			}
		}
	}
	rows, err := s.history.Logbook(ctx, sq)
	if err != nil {
		return nil, "", s.wrap(err)
	}
	entries = []LogbookEntry{}
	for _, r := range rows {
		e := LogbookEntry{At: r.At, Kind: r.Kind, EntityID: r.EntityID, DeviceID: r.DeviceID, Data: map[string]any{}}
		_ = json.Unmarshal(r.Data, &e.Data)
		e.Message = s.message(e)
		entries = append(entries, e)
	}
	if len(rows) == q.Limit && len(rows) > 0 {
		next = encodeCursor("l", rows[len(rows)-1].ID)
	}
	return entries, next, nil
}

// message is an entry's English text; the UI may build its own from kind
// and data.
func (s *Service) message(e LogbookEntry) string {
	entity := e.EntityID
	if en, ok := s.reg.Entity(e.EntityID); ok && en.Name != "" {
		entity = en.Name
	}
	device := e.DeviceID
	if d, ok := s.reg.Device(e.DeviceID); ok && d.Name != "" {
		device = d.Name
	}
	switch e.Kind {
	case "state_changed":
		switch st := e.Data["state"]; st {
		case "on", "off":
			return fmt.Sprintf("%s turned %s", entity, st)
		default:
			return fmt.Sprintf("%s changed to %v", entity, st)
		}
	case "availability":
		if e.Data["available"] == true {
			return entity + " is available again"
		}
		return entity + " became unavailable"
	case "event":
		if t, ok := e.Data["event_type"].(string); ok {
			return fmt.Sprintf("%s: %s", entity, t)
		}
		return entity + " was pressed"
	case "command":
		msg := fmt.Sprintf("%v sent to %s", e.Data["command"], entity)
		src, _ := e.Data["source"].(map[string]any)
		switch id, _ := src["id"].(string); src["kind"] {
		case "automation":
			msg += " by automation " + id
		case "user":
			if u, ok := s.user(id); ok {
				msg += " by " + u.DisplayName
			}
		}
		return msg
	case "device_joined":
		return device + " joined the network"
	case "device_interviewed":
		if e.Data["result"] == "successful" && e.Data["supported"] != false {
			return device + " was set up"
		}
		return device + " could not be set up"
	case "device_left":
		return device + " left the network"
	case "device_removed":
		return device + " was removed"
	}
	return e.Kind
}

// Cursors are opaque to clients: base64url of "<kind>:<n>:<n>…". They
// point at a row, so they don't expire.
func encodeCursor(kind string, pos ...int64) string {
	parts := []string{kind}
	for _, p := range pos {
		parts = append(parts, strconv.FormatInt(p, 10))
	}
	return base64.RawURLEncoding.EncodeToString([]byte(strings.Join(parts, ":")))
}

func decodeCursor(c, kind string, n int) ([]int64, bool) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return nil, false
	}
	parts := strings.Split(string(b), ":")
	if len(parts) != n+1 || parts[0] != kind {
		return nil, false
	}
	out := make([]int64, n)
	for i, p := range parts[1:] {
		v, err := strconv.ParseInt(p, 10, 64)
		if err != nil || v < 0 {
			return nil, false
		}
		out[i] = v
	}
	return out, true
}
