// Package link runs linked devices (rule-format §11): the members of a link
// keep the same on/off state, dimmable lights also the same brightness, and
// a button press toggles the link. It is a bus subscriber like the
// automation engine and uses the injected clock.
package link

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
)

// Timing (rule-format §11).
const (
	// Settle is how long a commanded member's own reports are ignored.
	Settle = 2 * time.Second
	// LoopRuns propagations within LoopWindow pause a link.
	LoopRuns   = 20
	LoopWindow = 10 * time.Second
	queueSize  = 4096
)

// SourceKind is the command source of link commands.
const SourceKind = "link"

const (
	on  = "on"
	off = "off"
)

// Service is the part of the service layer the engine uses.
type Service interface {
	SubscribeAll(size int) *state.Sub
	States(ids []string) []state.State
	Entity(id string) (service.Entity, bool)
	Links() []service.Link
	PauseLink(id string)
	Command(ctx context.Context, entityID, name string, params map[string]any) (service.Accepted, error)
}

// Options configures an Engine.
type Options struct {
	Service Service
	Clock   clock.Clock
	Logger  *slog.Logger
	// OnEvent, if set, is called after each bus event is handled (tests).
	OnEvent func(state.Event)
}

type press struct {
	link, eventType string
}

// pressKey tells presses apart: the event time, and the type for two
// presses reported at the same instant.
type pressKey struct {
	at        any
	eventType string
}

func keyOf(st state.State) pressKey {
	typ, _ := st.Attributes["event_type"].(string)
	return pressKey{at: st.State, eventType: typ}
}

// Engine keeps linked devices in step.
type Engine struct {
	opts Options

	mu       sync.Mutex
	links    map[string]service.Link // active (not paused) links
	member   map[string]string       // entity → link
	buttons  map[string][]press      // event entity → presses
	dimmable map[string]bool
	last     map[string]state.State
	pressed  map[string]pressKey  // button → its last press
	quiet    map[string]time.Time // entity → end of its settling window
	runs     map[string][]time.Time
}

// New returns an engine. Run starts it.
func New(opts Options) *Engine {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	return &Engine{opts: opts, quiet: map[string]time.Time{}, runs: map[string][]time.Time{}}
}

// Run reacts to state changes and link edits until ctx is cancelled.
func (e *Engine) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		sub := e.opts.Service.SubscribeAll(queueSize)
		e.mu.Lock()
		e.last = map[string]state.State{}
		e.pressed = map[string]pressKey{}
		for _, st := range e.opts.Service.States(nil) {
			e.last[st.EntityID] = st
			if st.Available {
				e.pressed[st.EntityID] = keyOf(st)
			}
		}
		e.mu.Unlock()
		e.reindex()
		e.loop(ctx, sub)
		sub.Close()
		if sub.Overflowed() {
			e.opts.Logger.Warn("link engine fell behind, resubscribing")
		}
	}
	return nil
}

func (e *Engine) loop(ctx context.Context, sub *state.Sub) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-sub.C():
			if !ok {
				return
			}
			switch ev.Type {
			case state.EventStateChanged:
				e.onState(ctx, ev.Data.(state.State))
			case service.EventLinkAdded, service.EventLinkUpdated, service.EventLinkRemoved,
				service.EventEntityAdded, service.EventEntityRemoved:
				e.reindex()
			}
			if e.opts.OnEvent != nil {
				e.opts.OnEvent(ev)
			}
		}
	}
}

// reindex rebuilds the member and button indexes from the saved links.
func (e *Engine) reindex() {
	links := map[string]service.Link{}
	member := map[string]string{}
	buttons := map[string][]press{}
	dimmable := map[string]bool{}
	for _, l := range e.opts.Service.Links() {
		if l.Paused {
			continue
		}
		links[l.ID] = l
		for _, m := range l.Doc.Entities {
			member[m] = l.ID
			if ent, ok := e.opts.Service.Entity(m); ok {
				dimmable[m] = isDimmable(ent)
			}
		}
		for _, b := range l.Doc.Buttons {
			buttons[b.Entity] = append(buttons[b.Entity], press{link: l.ID, eventType: b.EventType})
		}
	}
	e.mu.Lock()
	e.links, e.member, e.buttons, e.dimmable = links, member, buttons, dimmable
	for id := range e.runs {
		if _, ok := links[id]; !ok {
			delete(e.runs, id) // a saved (resumed) or removed link starts afresh
		}
	}
	e.mu.Unlock()
}

// isDimmable reports whether a light supports a brightness.
func isDimmable(ent service.Entity) bool {
	if ent.Domain != "light" {
		return false
	}
	var caps struct {
		Modes []string `json:"supported_color_modes"`
	}
	_ = json.Unmarshal(ent.Capabilities, &caps) // stored capabilities are always an object
	return slices.ContainsFunc(caps.Modes, func(m string) bool { return m != "onoff" })
}

// command is one command the engine sends.
type command struct {
	entity, name string
	params       map[string]any
}

func (e *Engine) onState(ctx context.Context, st state.State) {
	e.mu.Lock()
	prev, seen := e.last[st.EntityID]
	e.last[st.EntityID] = st
	var linkID string
	var cmds []command
	switch {
	case !seen:
	case len(e.buttons[st.EntityID]) > 0:
		linkID, cmds = e.onPress(st)
	case e.member[st.EntityID] != "":
		linkID, cmds = e.onMember(prev, st)
	}
	e.mu.Unlock()
	e.send(ctx, linkID, cmds)
}

// onPress handles a button's event. The caller holds e.mu.
func (e *Engine) onPress(st state.State) (string, []command) {
	k := keyOf(st)
	if !st.Available || st.State == state.Unknown || k == e.pressed[st.EntityID] {
		return "", nil // not a new press (an availability change keeps the state)
	}
	e.pressed[st.EntityID] = k
	typ := k.eventType
	for _, p := range e.buttons[st.EntityID] {
		if p.eventType != typ {
			continue
		}
		l := e.links[p.link]
		target := on
		for _, m := range l.Doc.Entities {
			if s := e.last[m]; s.Available && s.State == on {
				target = off
				break
			}
		}
		return e.propagate(l, "", target, nil)
	}
	return "", nil
}

// onMember handles a member's state change. The caller holds e.mu.
func (e *Engine) onMember(prev, st state.State) (string, []command) {
	id := st.EntityID
	if e.opts.Clock.Now().Before(e.quiet[id]) {
		return "", nil // settling after a command from this link
	}
	if !onOff(prev.State) || !onOff(st.State) {
		return "", nil // to or from unavailable or unknown
	}
	var bri *int
	if e.dimmable[id] && st.State == on {
		bri = brightness(st)
	}
	if prev.State == st.State && (bri == nil || equalPtr(bri, brightness(prev))) {
		return "", nil // nothing the link syncs changed
	}
	return e.propagate(e.links[e.member[id]], id, st.State.(string), bri)
}

// propagate works out the commands that bring the members other than src to
// target (and to bri, for dimmable lights). The caller holds e.mu.
func (e *Engine) propagate(l service.Link, src, target string, bri *int) (string, []command) {
	now := e.opts.Clock.Now()
	if e.loopy(l.ID, now) {
		e.opts.Logger.Warn("link paused by loop protection", "link", l.ID, "name", l.Doc.Name)
		e.opts.Service.PauseLink(l.ID) // takes only the service's lock; publishing never blocks
		delete(e.links, l.ID)
		for _, b := range l.Doc.Buttons {
			e.buttons[b.Entity] = slices.DeleteFunc(e.buttons[b.Entity], func(p press) bool { return p.link == l.ID })
		}
		for _, m := range l.Doc.Entities {
			delete(e.member, m)
		}
		return "", nil
	}
	var cmds []command
	for _, m := range l.Doc.Entities {
		if m == src {
			continue
		}
		cur, ok := e.last[m]
		if !ok {
			continue // no longer exists: a problem of the link
		}
		if !cur.Available {
			e.opts.Logger.Info("link member unavailable, skipped", "link", l.ID, "entity", m)
			continue
		}
		c := command{entity: m}
		switch {
		case target == off && cur.State != off:
			c.name = "turn_off"
		case target == on && cur.State != on:
			c.name = "turn_on"
			if bri != nil && e.dimmable[m] {
				c.params = map[string]any{"brightness_pct": *bri}
			}
		case target == on && bri != nil && e.dimmable[m] && !equalPtr(bri, brightness(cur)):
			c.name, c.params = "turn_on", map[string]any{"brightness_pct": *bri}
		default:
			continue // already matches: no echo
		}
		e.quiet[m] = now.Add(Settle)
		cmds = append(cmds, c)
	}
	return l.ID, cmds
}

// loopy records a propagation and reports whether the link just crossed the
// loop limit. The caller holds e.mu.
func (e *Engine) loopy(id string, now time.Time) bool {
	keep := e.runs[id][:0]
	for _, t := range e.runs[id] {
		if now.Sub(t) < LoopWindow {
			keep = append(keep, t)
		}
	}
	e.runs[id] = append(keep, now)
	return len(e.runs[id]) > LoopRuns
}

func (e *Engine) send(ctx context.Context, linkID string, cmds []command) {
	if len(cmds) == 0 {
		return
	}
	ctx = service.WithSource(ctx, service.Source{Kind: SourceKind, ID: linkID})
	for _, c := range cmds {
		if _, err := e.opts.Service.Command(ctx, c.entity, c.name, c.params); err != nil {
			e.opts.Logger.Warn("link command failed", "link", linkID, "entity", c.entity,
				"command", c.name, "code", service.CodeOf(err))
		}
	}
}

func onOff(v any) bool { return v == on || v == off }

// brightness reads a light's brightness_pct, or nil if it has none.
func brightness(st state.State) *int {
	var f float64
	switch v := st.Attributes["brightness_pct"].(type) {
	case float64:
		f = v
	case int:
		f = float64(v)
	default:
		return nil
	}
	n := int(math.Round(f))
	return &n
}

func equalPtr(a, b *int) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
