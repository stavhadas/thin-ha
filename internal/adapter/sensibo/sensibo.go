// Package sensibo is the Sensibo adapter: air conditioners controlled by
// Sensibo pods, through Sensibo's cloud API v2 (decision 0014). The owner's
// Sky pods have no local interface (docs/spikes/S-6.md), so this is the
// core's one cloud integration: it works only with internet access and is
// exempt from G-18. It talks to the API base only, over verified HTTPS.
//
// One request polls every pod of the account. A pod is added while pairing
// is open, like a Yeelight; pods added earlier come from the registry
// (Options.Known). Commands to one pod within Coalesce are merged and sent
// as one state, because the API allows only short bursts.
//
// The API key is a credential: the core stores it (decision 0014) and
// hands it over in Options.Key and SetCredential. It is never logged.
package sensibo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/clock"
)

// Name is the adapter's ID, stored on each of its devices.
const Name = "sensibo"

// DefaultBaseURL is Sensibo's API v2.
const DefaultBaseURL = "https://home.sensibo.com/api/v2"

// Defaults (docs/spikes/S-6.md: readings change about every 90 s; a burst
// of about 10 requests is refused).
const (
	DefaultPollEvery      = time.Minute
	DefaultCoalesce       = time.Second
	DefaultRequestTimeout = 15 * time.Second
	eventsSize            = 256
	// failuresBeforeDown: polls that may fail in a row before the pods are
	// shown unavailable, so one lost request doesn't flap them.
	failuresBeforeDown = 2
)

// Status reasons.
const (
	ReasonNoCredential      = "no_credential"      //nolint:gosec // a status reason, not a credential
	ReasonCredentialRefused = "credential_refused" //nolint:gosec // a status reason, not a credential
	ReasonUnreachable       = "cloud_unreachable"
)

// Options configures an Adapter.
type Options struct {
	Clock  clock.Clock
	Logger *slog.Logger
	// Known are the devices added earlier, as the registry has them.
	Known []adapter.Device
	// Key is the API key; "" until the user sets one.
	Key            string
	BaseURL        string       // default DefaultBaseURL
	HTTPClient     *http.Client // default: 15 s timeout
	PollEvery      time.Duration
	Coalesce       time.Duration
	RequestTimeout time.Duration
}

type device struct {
	dev     adapter.Device
	pod     pod
	have    bool // pod holds a report
	online  bool
	pending *batch
}

// batch is a merged change waiting to be sent.
type batch struct {
	a    *Adapter
	d    *device
	st   acState
	done chan struct{}
	err  error
}

// fire sends the batch when its coalesce window ends, on a goroutine of its
// own: a send may wait for Sensibo's rate limit.
func (b *batch) fire() { b.a.wg.Go(b.send) }

func (b *batch) send() { b.a.flush(b.d, b) }

// Adapter polls Sensibo's API and sends AC commands.
type Adapter struct {
	opts   Options
	api    *api
	events chan adapter.Event

	emitMu sync.Mutex
	closed bool

	mu          sync.Mutex
	key         string
	status      adapter.Status
	devices     map[string]*device
	order       []string
	seen        map[string]pod // on the account, not added
	failures    int
	holdUntil   time.Time // rate-limited until
	permitTimer clock.Timer
	pollNow     chan struct{}
	ctx         context.Context
	wg          sync.WaitGroup // sends in flight
}

// New returns an adapter. Run starts it.
func New(opts Options) *Adapter {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.BaseURL == "" {
		opts.BaseURL = DefaultBaseURL
	}
	if opts.PollEvery <= 0 {
		opts.PollEvery = DefaultPollEvery
	}
	if opts.Coalesce <= 0 {
		opts.Coalesce = DefaultCoalesce
	}
	if opts.RequestTimeout <= 0 {
		opts.RequestTimeout = DefaultRequestTimeout
	}
	a := &Adapter{opts: opts, api: newAPI(opts.BaseURL, opts.HTTPClient), events: make(chan adapter.Event, eventsSize),
		key: opts.Key, devices: map[string]*device{}, seen: map[string]pod{}, pollNow: make(chan struct{}, 1),
		status: adapter.Status{State: adapter.StatusStarting, Reason: "starting"}}
	for _, k := range opts.Known {
		d := &device{dev: k}
		d.dev.Capabilities = slices.Clone(k.Capabilities)
		a.devices[k.ID] = d
		a.order = append(a.order, k.ID)
	}
	return a
}

// DeviceID is the hub's ID of a pod: Sensibo's pod IDs are short strings,
// and device IDs are 64-bit (entity-model §1.1).
func DeviceID(podID string) string {
	h := sha256.Sum256([]byte("sensibo:" + podID))
	return "0x" + hex.EncodeToString(h[:8])
}

// Name returns "sensibo".
func (a *Adapter) Name() string { return Name }

// Events delivers adapter events. It is closed when Run returns.
func (a *Adapter) Events() <-chan adapter.Event { return a.events }

// Status returns the current status.
func (a *Adapter) Status() adapter.Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status
}

// HasCredential reports whether an API key is set.
func (a *Adapter) HasCredential() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.key != ""
}

// Devices returns the added devices.
func (a *Adapter) Devices() []adapter.Device {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]adapter.Device, 0, len(a.order))
	for _, id := range a.order {
		d := a.devices[id].dev
		d.Capabilities = slices.Clone(d.Capabilities)
		out = append(out, d)
	}
	return out
}

func (a *Adapter) emit(ev adapter.Event) {
	if ev.At.IsZero() {
		ev.At = a.opts.Clock.Now()
	}
	a.emitMu.Lock()
	defer a.emitMu.Unlock()
	if a.closed {
		return
	}
	select {
	case a.events <- ev:
	default:
		a.opts.Logger.Warn("sensibo event queue full, event dropped", "kind", ev.Kind, "device", ev.DeviceID)
	}
}

// Run polls the API until ctx is cancelled.
func (a *Adapter) Run(ctx context.Context) error {
	defer func() {
		a.emitMu.Lock()
		a.closed = true
		close(a.events)
		a.emitMu.Unlock()
	}()
	a.mu.Lock()
	a.ctx = ctx
	known := slices.Clone(a.order)
	a.mu.Unlock()
	for _, id := range known { // offline until the first poll
		a.emit(adapter.Event{Kind: adapter.EventAvailability, DeviceID: id, Available: false})
	}
	for {
		a.poll(ctx)
		select {
		case <-ctx.Done():
			a.mu.Lock()
			if a.permitTimer != nil {
				a.permitTimer.Stop()
			}
			a.mu.Unlock()
			a.wg.Wait()
			return nil
		case <-a.opts.Clock.After(a.opts.PollEvery):
		case <-a.pollNow:
		}
	}
}

// setState changes the adapter state, keeping the pairing fields.
func (a *Adapter) setState(state, reason string) {
	a.mu.Lock()
	changed := a.status.State != state || a.status.Reason != reason
	a.status.State, a.status.Reason = state, reason
	if state != adapter.StatusReady && a.status.PermitJoin {
		a.status.PermitJoin, a.status.PermitJoinUntil = false, time.Time{}
		if a.permitTimer != nil {
			a.permitTimer.Stop()
			a.permitTimer = nil
		}
	}
	a.mu.Unlock()
	if changed {
		a.emit(adapter.Event{Kind: adapter.EventStatus})
	}
}

// allOffline marks every added pod unavailable.
func (a *Adapter) allOffline() {
	a.mu.Lock()
	var ids []string
	for _, id := range a.order {
		if d := a.devices[id]; d.online {
			d.online = false
			ids = append(ids, id)
		}
	}
	a.mu.Unlock()
	for _, id := range ids {
		a.emit(adapter.Event{Kind: adapter.EventAvailability, DeviceID: id, Available: false})
	}
}

// poll reads every pod once.
func (a *Adapter) poll(ctx context.Context) {
	a.mu.Lock()
	key, hold := a.key, a.holdUntil
	a.mu.Unlock()
	if key == "" {
		a.setState(adapter.StatusDown, ReasonNoCredential)
		a.allOffline()
		return
	}
	if a.opts.Clock.Now().Before(hold) {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, a.opts.RequestTimeout)
	pods, err := a.api.pods(rctx, key)
	cancel()
	if ctx.Err() != nil {
		return
	}
	var rl *rateLimited
	switch {
	case err == nil:
	case errors.Is(err, errAuth):
		a.opts.Logger.Warn("sensibo refused the api key")
		a.setState(adapter.StatusDown, ReasonCredentialRefused)
		a.allOffline()
		return
	case errors.As(err, &rl):
		a.mu.Lock()
		a.holdUntil = a.opts.Clock.Now().Add(rl.wait)
		a.mu.Unlock()
		return
	default:
		a.mu.Lock()
		a.failures++
		n := a.failures
		a.mu.Unlock()
		a.opts.Logger.Warn("sensibo poll failed", "err", err, "in_a_row", n)
		if n >= failuresBeforeDown {
			a.setState(adapter.StatusDegraded, ReasonUnreachable)
			a.allOffline()
		}
		return
	}
	a.mu.Lock()
	a.failures = 0
	a.mu.Unlock()
	a.setState(adapter.StatusReady, "")
	a.apply(pods)
}

// apply takes one poll's pods: updates the added ones, remembers the rest
// and adds them if pairing is open.
func (a *Adapter) apply(pods []pod) {
	a.mu.Lock()
	open := a.status.PermitJoin
	listed := map[string]bool{}
	var add []string
	var evs []adapter.Event
	devicesChanged := false
	for _, p := range pods {
		id := DeviceID(p.ID)
		listed[id] = true
		d, ok := a.devices[id]
		if !ok {
			a.seen[id] = p
			if open {
				add = append(add, id)
			}
			continue
		}
		if a.describe(d, p) {
			devicesChanged = true
		}
		if d.online != p.Connection.IsAlive {
			d.online = p.Connection.IsAlive
			evs = append(evs, adapter.Event{Kind: adapter.EventAvailability, DeviceID: id, Available: d.online})
		}
		evs = append(evs, adapter.Event{Kind: adapter.EventState, DeviceID: id, Values: values(p)})
	}
	for _, id := range a.order { // no longer on the account
		if d := a.devices[id]; !listed[id] && d.online {
			d.online = false
			evs = append(evs, adapter.Event{Kind: adapter.EventAvailability, DeviceID: id, Available: false})
		}
	}
	a.mu.Unlock()
	if devicesChanged {
		a.emit(adapter.Event{Kind: adapter.EventDevices})
	}
	for _, ev := range evs {
		a.emit(ev)
	}
	slices.Sort(add)
	for _, id := range add {
		a.add(id)
	}
}

// describe takes a pod's report into its device. The caller holds a.mu. It
// reports whether the device description changed.
func (a *Adapter) describe(d *device, p pod) bool {
	before := d.dev
	d.pod, d.have = p, true
	d.dev.Manufacturer, d.dev.Model, d.dev.Firmware = "Sensibo", p.Model, p.Firmware
	d.dev.Name = p.Room.Name
	d.dev.PowerSource, d.dev.Interview, d.dev.Supported = adapter.PowerMains, adapter.InterviewSuccessful, true
	d.dev.Capabilities = capabilities(p)
	return !reflect.DeepEqual(before, d.dev)
}

// add makes a pod on the account one of the adapter's devices.
func (a *Adapter) add(id string) {
	a.mu.Lock()
	p, ok := a.seen[id]
	if _, added := a.devices[id]; !ok || added {
		a.mu.Unlock()
		return
	}
	delete(a.seen, id)
	d := &device{dev: adapter.Device{ID: id}, online: p.Connection.IsAlive}
	a.describe(d, p)
	a.devices[id] = d
	a.order = append(a.order, id)
	a.mu.Unlock()
	a.opts.Logger.Info("sensibo added", "device", id, "model", p.Model)
	a.emit(adapter.Event{Kind: adapter.EventJoined, DeviceID: id})
	a.emit(adapter.Event{Kind: adapter.EventDevices})
	a.emit(adapter.Event{Kind: adapter.EventInterview, DeviceID: id, Interview: adapter.InterviewSuccessful, Supported: true})
	a.emit(adapter.Event{Kind: adapter.EventAvailability, DeviceID: id, Available: d.online})
	a.emit(adapter.Event{Kind: adapter.EventState, DeviceID: id, Values: values(p)})
}

// PermitJoin opens pairing for seconds, or closes it with 0. While open,
// every pod on the account that isn't added yet is added.
func (a *Adapter) PermitJoin(_ context.Context, seconds int) error {
	a.mu.Lock()
	if a.status.State != adapter.StatusReady {
		a.mu.Unlock()
		return adapter.ErrUnavailable
	}
	if a.permitTimer != nil {
		a.permitTimer.Stop()
		a.permitTimer = nil
	}
	a.status.PermitJoin, a.status.PermitJoinUntil = seconds > 0, time.Time{}
	var found []string
	if seconds > 0 {
		a.status.PermitJoinUntil = a.opts.Clock.Now().Add(time.Duration(seconds) * time.Second)
		a.permitTimer = a.opts.Clock.AfterFunc(time.Duration(seconds)*time.Second, a.closePermit)
		for id := range a.seen {
			found = append(found, id)
		}
	}
	a.mu.Unlock()
	a.emit(adapter.Event{Kind: adapter.EventStatus})
	slices.Sort(found)
	for _, id := range found {
		a.add(id)
	}
	if seconds > 0 {
		a.wake()
	}
	return nil
}

func (a *Adapter) wake() {
	select {
	case a.pollNow <- struct{}{}:
	default:
	}
}

// closePermit ends pairing when its time is up.
func (a *Adapter) closePermit() {
	a.mu.Lock()
	open := a.status.PermitJoin
	a.status.PermitJoin, a.status.PermitJoinUntil, a.permitTimer = false, time.Time{}, nil
	a.mu.Unlock()
	if open {
		a.emit(adapter.Event{Kind: adapter.EventStatus})
	}
}

// Command applies a domain command to a pod's AC state. Commands to the
// same pod within Coalesce are merged and sent as one state; each returns
// once that state has been sent.
func (a *Adapter) Command(ctx context.Context, cmd adapter.Command) error {
	a.mu.Lock()
	d, ok := a.devices[cmd.DeviceID]
	if !ok {
		a.mu.Unlock()
		return adapter.ErrUnknownDevice
	}
	if a.status.State != adapter.StatusReady {
		a.mu.Unlock()
		return adapter.ErrUnavailable
	}
	if !d.have || !d.online {
		a.mu.Unlock()
		return fmt.Errorf("%w: %s is offline", adapter.ErrUnknownDevice, cmd.DeviceID)
	}
	base := d.pod.ACState
	if d.pending != nil {
		base = d.pending.st
	}
	next, err := plan(d.pod, base, cmd)
	if err != nil {
		a.mu.Unlock()
		return err
	}
	b := d.pending
	if b == nil {
		b = &batch{a: a, d: d, done: make(chan struct{})}
		d.pending = b
		a.opts.Clock.AfterFunc(a.opts.Coalesce, b.fire)
	}
	b.st = next
	a.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-b.done:
		return b.err
	}
}

// flush sends a merged change, retrying once if Sensibo asks to wait.
func (a *Adapter) flush(d *device, b *batch) {
	defer close(b.done)
	a.mu.Lock()
	d.pending = nil
	key, podID, ctx, st := a.key, d.pod.ID, a.ctx, b.st
	a.mu.Unlock()
	if ctx == nil {
		b.err = adapter.ErrUnavailable
		return
	}
	var got acState
	var err error
	for attempt := 0; ; attempt++ {
		rctx, cancel := context.WithTimeout(ctx, a.opts.RequestTimeout)
		got, err = a.api.setState(rctx, key, podID, st)
		cancel()
		var rl *rateLimited
		if attempt > 0 || !errors.As(err, &rl) {
			break
		}
		select {
		case <-ctx.Done():
			b.err = ctx.Err()
			return
		case <-a.opts.Clock.After(rl.wait):
		}
	}
	var ae *apiError
	switch {
	case err == nil:
	case errors.Is(err, errAuth):
		a.setState(adapter.StatusDown, ReasonCredentialRefused)
		b.err = fmt.Errorf("%w: %w", adapter.ErrUnavailable, err)
		return
	case errors.Is(err, errRateLimit), errors.Is(err, context.DeadlineExceeded):
		b.err = fmt.Errorf("%w: %w", adapter.ErrTimeout, err)
		return
	case errors.As(err, &ae):
		b.err = fmt.Errorf("%w: %w", adapter.ErrRejected, err)
		return
	default:
		b.err = fmt.Errorf("%w: %w", adapter.ErrUnavailable, err)
		return
	}
	if len(got) == 0 {
		got = st
	}
	a.mu.Lock()
	d.pod.ACState = got
	p := d.pod
	a.mu.Unlock()
	a.emit(adapter.Event{Kind: adapter.EventState, DeviceID: d.dev.ID, Values: values(p)})
}

// SetCredential checks an API key with Sensibo and uses it from now on; ""
// removes the key.
func (a *Adapter) SetCredential(ctx context.Context, secret string) error {
	if secret == "" {
		a.mu.Lock()
		a.key = ""
		a.mu.Unlock()
		a.setState(adapter.StatusDown, ReasonNoCredential)
		a.allOffline()
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, a.opts.RequestTimeout)
	defer cancel()
	_, err := a.api.pods(rctx, secret)
	switch {
	case errors.Is(err, errAuth):
		return adapter.ErrBadCredential
	case err != nil:
		return fmt.Errorf("%w: %w", adapter.ErrUnavailable, err)
	}
	a.mu.Lock()
	a.key, a.failures, a.holdUntil = secret, 0, time.Time{}
	a.mu.Unlock()
	a.wake()
	return nil
}

// RemoveDevice forgets a pod. It stays on the Sensibo account and is added
// again the next time pairing is open.
func (a *Adapter) RemoveDevice(_ context.Context, id string, _ bool) error {
	a.mu.Lock()
	d, ok := a.devices[id]
	if !ok {
		a.mu.Unlock()
		return nil
	}
	delete(a.devices, id)
	a.order = slices.DeleteFunc(a.order, func(x string) bool { return x == id })
	if d.have {
		a.seen[id] = d.pod
	}
	a.mu.Unlock()
	a.emit(adapter.Event{Kind: adapter.EventLeft, DeviceID: id})
	a.emit(adapter.Event{Kind: adapter.EventDevices})
	return nil
}
