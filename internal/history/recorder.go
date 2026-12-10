package history

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"math"
	"reflect"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/registry"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
)

// Write strategy (arch §9).
const (
	FlushEvery = 5 * time.Minute  // the longest a recorded row waits in memory (decision 0010)
	FlushRows  = 500              // a batch this big is written at once
	Refresh    = 15 * time.Minute // a numeric value is stored at least this often while it reports
	// Keyframe is how often every entity's current state is written, so
	// that the state at the start of any range is at most Lookback back
	// (the history table has no per-entity index; G-07).
	Keyframe     = 6 * time.Hour
	Lookback     = 2 * Keyframe
	PurgeEvery   = time.Hour
	purgeBatch   = 1000
	queueSize    = 4096
	maxPending   = 20 * FlushRows // pending rows kept while the database refuses writes
	unavailable  = "unavailable"
	stateChanged = "state_changed"
)

// Logbook kinds the recorder writes (LogbookPage.kind).
const (
	KindStateChanged      = "state_changed"
	KindAvailability      = "availability"
	KindEvent             = "event"
	KindDeviceJoined      = "device_joined"
	KindDeviceInterviewed = "device_interviewed"
	KindDeviceLeft        = "device_left"
	KindDeviceRemoved     = "device_removed"
	KindCommand           = "command"
)

// deviceEvents are the bus events (service.Event*) that go into the logbook
// as they are.
var deviceEvents = map[string]string{
	"device_joined":      KindDeviceJoined,
	"device_interviewed": KindDeviceInterviewed,
	"device_left":        KindDeviceLeft,
	"device_removed":     KindDeviceRemoved,
}

// band is a deadband: a numeric state is stored when it moved by at least
// abs, or by at least rel of the last stored value.
type band struct{ abs, rel float64 }

// deadbands per device class (arch §9). Classes not listed store every
// change.
var deadbands = map[string]band{
	"temperature":     {abs: 0.2},
	"humidity":        {abs: 1},
	"pressure":        {abs: 0.5},
	"illuminance":     {abs: 5, rel: 0.05},
	"power":           {abs: 1, rel: 0.01},
	"current":         {abs: 0.05, rel: 0.01},
	"voltage":         {abs: 1, rel: 0.01},
	"energy":          {abs: 0.1},
	"battery":         {abs: 1},
	"signal_strength": {abs: 20},
}

// Store is where history goes (internal/store).
type Store interface {
	AppendHistory(ctx context.Context, states []store.HistoryState, events []store.HistoryEvent) error
	PurgeHistory(ctx context.Context, before time.Time, batch int) (int64, error)
	LatestHistoryStates(ctx context.Context, window time.Duration) ([]store.HistoryState, error)
}

// Options wires a Recorder.
type Options struct {
	Store  Store
	States *state.Store
	// Entity looks up an entity in the registry.
	Entity func(id string) (registry.Entity, bool)
	// RetentionDays returns how many days of history to keep (FR-50).
	RetentionDays func(ctx context.Context) (int, error)
	Clock         clock.Clock
	Logger        *slog.Logger
}

// last is what was last stored for an entity.
type last struct {
	value     any
	attrs     map[string]float64
	at        time.Time
	available bool
}

// Recorder writes state history and the logbook in batches (FR-50, FR-52,
// G-07). It is safe for concurrent use.
type Recorder struct {
	opts Options

	mu      sync.Mutex
	last    map[string]*last
	presses map[string]any // event entities: the last press seen
	states  []store.HistoryState
	events  []store.HistoryEvent
	flushed int // rows written, for tests and metrics
}

// New returns a recorder. Restore, then Run start it.
func New(opts Options) *Recorder {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	return &Recorder{opts: opts, last: map[string]*last{}, presses: map[string]any{}}
}

// Restore puts the newest stored state of each known entity back into the
// state store (arch §6.1), so that a device that doesn't report at once
// still shows its last value. Call it before Run.
func (r *Recorder) Restore(ctx context.Context) error {
	rows, err := r.opts.Store.LatestHistoryStates(ctx, Lookback)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, row := range rows {
		if e, ok := r.opts.Entity(row.EntityID); !ok || e.DeviceID == "" {
			continue // gone, or a helper, which restores its own state
		}
		var v any
		if err := json.Unmarshal(row.State, &v); err != nil || v == unavailable || v == state.Unknown {
			continue
		}
		var attrs map[string]float64
		if len(row.Attrs) > 0 {
			_ = json.Unmarshal(row.Attrs, &attrs)
		}
		generic := map[string]any{}
		for k, a := range attrs {
			generic[k] = a
		}
		r.opts.States.Apply(row.EntityID, v, generic)
		r.last[row.EntityID] = &last{value: v, attrs: attrs, at: row.At, available: true}
		n++
	}
	r.opts.Logger.Info("history restored", "entities", n)
	return nil
}

// Run records until ctx is cancelled, then writes what is pending.
func (r *Recorder) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.purgeLoop(ctx)
	}()
	defer wg.Wait()

	sub := r.opts.States.Watch(queueSize, nil)
	defer func() { sub.Close() }()
	flush := r.opts.Clock.After(FlushEvery)
	keyframe := r.opts.Clock.After(Keyframe)
	for {
		select {
		case <-ctx.Done():
			r.flush(context.WithoutCancel(ctx))
			return nil
		case <-flush:
			r.flush(ctx)
			flush = r.opts.Clock.After(FlushEvery)
		case <-keyframe:
			r.keyframe()
			keyframe = r.opts.Clock.After(Keyframe)
		case ev, ok := <-sub.C():
			if !ok {
				// The queue overflowed: start again from a snapshot. The
				// deadbands keep the snapshot from writing unchanged values.
				r.opts.Logger.Warn("history recorder fell behind")
				var snap []state.State
				snap, sub = r.opts.States.Subscribe(queueSize, nil)
				for _, st := range snap {
					r.record(state.Event{Type: stateChanged, EntityID: st.EntityID, Data: st})
				}
				continue
			}
			if r.record(ev) {
				r.flush(ctx)
			}
		}
	}
}

// record turns one bus event into pending rows. It reports true when the
// batch is big enough to write.
func (r *Recorder) record(ev state.Event) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.opts.Clock.Now()
	switch {
	case ev.Type == stateChanged:
		if st, ok := ev.Data.(state.State); ok {
			r.recordState(st, now)
		}
	case ev.Type == "command":
		if e, ok := r.opts.Entity(ev.EntityID); ok {
			data, _ := ev.Data.(map[string]any)
			r.event(now, KindCommand, ev.EntityID, e.DeviceID, data)
		}
	case ev.Type == "entity_removed":
		delete(r.last, ev.EntityID)
		delete(r.presses, ev.EntityID)
	case deviceEvents[ev.Type] != "":
		data, _ := ev.Data.(map[string]any)
		if ev.Type == "device_interviewed" && data["result"] == "started" {
			break // the outcome follows
		}
		deviceID, _ := data["device_id"].(string)
		r.event(now, deviceEvents[ev.Type], "", deviceID, without(data, "device_id", "at"))
	}
	return len(r.states)+len(r.events) >= FlushRows
}

// recordState applies the write rules of arch §9 to one state change. The
// caller holds r.mu.
func (r *Recorder) recordState(st state.State, now time.Time) {
	e, ok := r.opts.Entity(st.EntityID)
	if !ok {
		return
	}
	prev := r.last[st.EntityID]
	if !st.Available {
		if prev == nil || prev.available {
			r.store(st.EntityID, now, unavailable, nil, false)
			r.event(now, KindAvailability, st.EntityID, e.DeviceID, map[string]any{"available": false})
		}
		return
	}
	if prev != nil && !prev.available {
		r.event(now, KindAvailability, st.EntityID, e.DeviceID, map[string]any{"available": true})
		prev = nil // store the value it came back with
	}
	if st.State == state.Unknown {
		return
	}
	attrs := numeric(st.Attributes)

	if e.Domain == "event" {
		// The state is the time of the last press; the logbook has the
		// presses, the history only the availability.
		if p, seen := r.presses[st.EntityID]; !seen || p != st.State {
			r.presses[st.EntityID] = st.State
			data := map[string]any{}
			if t, ok := st.Attributes["event_type"]; ok {
				data["event_type"] = t
			}
			r.event(now, KindEvent, st.EntityID, e.DeviceID, data)
		}
		r.last[st.EntityID] = &last{value: st.State, at: now, available: true}
		return
	}

	if v, isNum := st.State.(float64); isNum {
		if prev != nil && !r.due(e.DeviceClass, v, prev, now) {
			return
		}
		r.store(st.EntityID, now, v, attrs, true)
		return
	}
	changed := prev == nil || !reflect.DeepEqual(prev.value, st.State)
	if !changed && maps.Equal(prev.attrs, attrs) {
		return
	}
	r.store(st.EntityID, now, st.State, attrs, true)
	if changed && prev != nil {
		r.event(now, KindStateChanged, st.EntityID, e.DeviceID, map[string]any{"state": st.State})
	}
}

// keyframe queues the current state of every entity (but event entities,
// whose state is a press time).
func (r *Recorder) keyframe() {
	states := r.opts.States.List()
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.opts.Clock.Now()
	for _, st := range states {
		e, ok := r.opts.Entity(st.EntityID)
		switch {
		case !ok || e.Domain == "event":
		case !st.Available:
			r.store(st.EntityID, now, unavailable, nil, false)
		case st.State != state.Unknown:
			r.store(st.EntityID, now, st.State, numeric(st.Attributes), true)
		}
	}
}

// due reports whether a numeric value is to be stored: it left the
// deadband, the last stored value wasn't a number, or Refresh has passed.
func (r *Recorder) due(class string, v float64, prev *last, now time.Time) bool {
	p, ok := prev.value.(float64)
	if !ok || now.Sub(prev.at) >= Refresh {
		return true
	}
	b := deadbands[class]
	limit := math.Max(b.abs, b.rel*math.Abs(p))
	d := math.Abs(v - p)
	if limit == 0 {
		return d > 0
	}
	return d >= limit-1e-9
}

// store queues a history row. The caller holds r.mu.
func (r *Recorder) store(id string, now time.Time, v any, attrs map[string]float64, available bool) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	row := store.HistoryState{EntityID: id, At: now, State: b}
	if len(attrs) > 0 {
		row.Attrs, _ = json.Marshal(attrs)
	}
	r.states = append(r.states, row)
	r.last[id] = &last{value: v, attrs: attrs, at: now, available: available}
}

// event queues a logbook row. The caller holds r.mu.
func (r *Recorder) event(now time.Time, kind, entityID, deviceID string, data map[string]any) {
	b, err := json.Marshal(data)
	if err != nil || data == nil {
		b = []byte("{}")
	}
	r.events = append(r.events, store.HistoryEvent{At: now, Kind: kind, EntityID: entityID, DeviceID: deviceID, Data: b})
}

// Flush writes what is pending now (before a backup snapshot, in tests).
func (r *Recorder) Flush(ctx context.Context) { r.flush(ctx) }

// flush writes the pending rows in one transaction. If the write fails the
// rows are kept for the next flush, up to maxPending.
func (r *Recorder) flush(ctx context.Context) {
	r.mu.Lock()
	states, events := r.states, r.events
	r.states, r.events = nil, nil
	r.mu.Unlock()
	if len(states)+len(events) == 0 {
		return
	}
	if err := r.opts.Store.AppendHistory(ctx, states, events); err != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(states)+len(events)+len(r.states)+len(r.events) > maxPending {
			r.opts.Logger.Error("history dropped", "err", err.Error(), "rows", len(states)+len(events))
			return
		}
		r.opts.Logger.Warn("history write failed", "err", err.Error())
		r.states, r.events = append(states, r.states...), append(events, r.events...)
		return
	}
	r.mu.Lock()
	r.flushed += len(states) + len(events)
	r.mu.Unlock()
}

// Flushed returns how many rows have been written.
func (r *Recorder) Flushed() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.flushed
}

// purgeLoop deletes rows older than the retention now and every PurgeEvery.
func (r *Recorder) purgeLoop(ctx context.Context) {
	for {
		r.purge(ctx)
		select {
		case <-ctx.Done():
			return
		case <-r.opts.Clock.After(PurgeEvery):
		}
	}
}

func (r *Recorder) purge(ctx context.Context) {
	days, err := r.opts.RetentionDays(ctx)
	if err != nil {
		r.opts.Logger.Warn("history retention unknown", "err", err.Error())
		return
	}
	before := r.opts.Clock.Now().Add(-time.Duration(days) * 24 * time.Hour)
	var total int64
	for ctx.Err() == nil {
		n, err := r.opts.Store.PurgeHistory(ctx, before, purgeBatch)
		if err != nil {
			r.opts.Logger.Warn("history purge failed", "err", err.Error())
			return
		}
		total += n
		if n < purgeBatch {
			break
		}
	}
	if total > 0 {
		r.opts.Logger.Info("history purged", "rows", total, "retention_days", days)
	}
}

// numeric keeps the numeric attributes (HistoryPage: numeric attributes
// only).
func numeric(attrs map[string]any) map[string]float64 {
	var out map[string]float64
	for k, v := range attrs {
		if f, ok := v.(float64); ok {
			if out == nil {
				out = map[string]float64{}
			}
			out[k] = f
		}
	}
	return out
}

func without(m map[string]any, keys ...string) map[string]any {
	out := maps.Clone(m)
	for _, k := range keys {
		delete(out, k)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out
}
