// Package yeelight is the Yeelight adapter: Wi-Fi lights controlled over
// Yeelight's local LAN protocol (discovery on 239.255.255.250:1982, JSON
// lines over TCP 55443), with no cloud (decision 0013). Only this package
// and the wiring know the protocol; the core sees internal/adapter types.
//
// A device is added while pairing is open: every Yeelight found on the LAN
// that isn't added yet joins then, like a Zigbee device joining an open
// network. The devices added earlier come from the registry (Options.Known),
// so they are listed before discovery finds them again after a restart.
package yeelight

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/clock"
)

// Name is the adapter's ID, stored on each of its devices.
const Name = "yeelight"

// MulticastAddr is where Yeelights answer searches and announce themselves.
const MulticastAddr = "239.255.255.250:1982"

// Defaults.
const (
	DefaultSearchEvery    = 5 * time.Minute
	DefaultRequestTimeout = 5 * time.Second
	DefaultHeartbeat      = 30 * time.Second
	// A device allows about 60 commands a minute; stay under it.
	defaultBurst  = 10
	defaultRefill = time.Second
	maxBackoff    = time.Minute
	eventsSize    = 256
	dialTimeout   = 3 * time.Second
	rateWait      = 3 * time.Second
)

// Options configures an Adapter.
type Options struct {
	Clock  clock.Clock
	Logger *slog.Logger
	// Known are the devices added earlier, as the registry has them.
	Known []adapter.Device
	// SearchAddrs are where searches go; default MulticastAddr.
	SearchAddrs []string
	// ListenAddr is the multicast group to hear announcements on; default
	// MulticastAddr, "-" for none.
	ListenAddr     string
	SearchEvery    time.Duration // default DefaultSearchEvery
	RequestTimeout time.Duration // default DefaultRequestTimeout
	Heartbeat      time.Duration // default DefaultHeartbeat
}

type device struct {
	dev     adapter.Device
	support []string
	lights  []light
	addr    string
	props   map[string]string
	conn    *conn
	online  bool
	running bool          // a connection loop runs for it
	stop    chan struct{} // closed when the device is removed
	wake    chan struct{} // its address changed: reconnect now
	tokens  float64
	last    time.Time
}

// Adapter talks to Yeelights on the LAN.
type Adapter struct {
	opts   Options
	events chan adapter.Event

	emitMu sync.Mutex
	closed bool

	mu          sync.Mutex
	status      adapter.Status
	devices     map[string]*device
	order       []string
	seen        map[string]advert // found on the LAN, not added
	permitTimer clock.Timer
	searchNow   chan struct{}
	ctx         context.Context
	wg          sync.WaitGroup
}

// New returns an adapter. Run starts it.
func New(opts Options) *Adapter {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if len(opts.SearchAddrs) == 0 {
		opts.SearchAddrs = []string{MulticastAddr}
	}
	if opts.ListenAddr == "" {
		opts.ListenAddr = MulticastAddr
	}
	if opts.SearchEvery <= 0 {
		opts.SearchEvery = DefaultSearchEvery
	}
	if opts.RequestTimeout <= 0 {
		opts.RequestTimeout = DefaultRequestTimeout
	}
	if opts.Heartbeat <= 0 {
		opts.Heartbeat = DefaultHeartbeat
	}
	a := &Adapter{opts: opts, events: make(chan adapter.Event, eventsSize), devices: map[string]*device{},
		seen: map[string]advert{}, searchNow: make(chan struct{}, 1),
		status: adapter.Status{State: adapter.StatusStarting, Reason: "starting"}}
	for _, k := range opts.Known {
		d := &device{dev: k, props: map[string]string{}, stop: make(chan struct{}), wake: make(chan struct{}, 1), tokens: defaultBurst}
		d.dev.Capabilities = slices.Clone(k.Capabilities)
		for _, c := range k.Capabilities {
			switch c.Key {
			case ambientLight.key:
				d.lights = append(d.lights, ambientLight)
			case mainLight.key:
				d.lights = append(d.lights, mainLight)
			}
		}
		a.devices[k.ID] = d
		a.order = append(a.order, k.ID)
	}
	return a
}

// Name returns "yeelight".
func (a *Adapter) Name() string { return Name }

// Events delivers adapter events. It is closed when Run returns.
func (a *Adapter) Events() <-chan adapter.Event { return a.events }

// Status returns the current status.
func (a *Adapter) Status() adapter.Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status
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
		a.opts.Logger.Warn("yeelight event queue full, event dropped", "kind", ev.Kind, "device", ev.DeviceID)
	}
}

// Run discovers and connects devices until ctx is cancelled.
func (a *Adapter) Run(ctx context.Context) error {
	defer func() {
		a.emitMu.Lock()
		a.closed = true
		close(a.events)
		a.emitMu.Unlock()
	}()
	search, err := net.ListenUDP("udp4", nil)
	if err != nil {
		a.setStatus(adapter.Status{State: adapter.StatusDown, Reason: "network"})
		<-ctx.Done()
		return nil
	}
	var listen *net.UDPConn
	if a.opts.ListenAddr != "-" {
		if group, err := net.ResolveUDPAddr("udp4", a.opts.ListenAddr); err == nil {
			listen, err = net.ListenMulticastUDP("udp4", nil, group)
			if err != nil {
				a.opts.Logger.Warn("yeelight announcements not heard; searching only", "err", err)
			}
		}
	}

	a.mu.Lock()
	a.ctx = ctx
	a.status = adapter.Status{State: adapter.StatusReady}
	known := slices.Clone(a.order)
	a.mu.Unlock()
	a.emit(adapter.Event{Kind: adapter.EventStatus})
	for _, id := range known { // offline until connected
		a.emit(adapter.Event{Kind: adapter.EventAvailability, DeviceID: id, Available: false})
	}

	a.wg.Go(func() { a.readAdverts(search) })
	if listen != nil {
		a.wg.Go(func() { a.readAdverts(listen) })
	}
	a.wg.Go(func() { a.searchLoop(ctx, search) })

	<-ctx.Done()
	_ = search.Close()
	if listen != nil {
		_ = listen.Close()
	}
	a.mu.Lock()
	if a.permitTimer != nil {
		a.permitTimer.Stop()
	}
	a.mu.Unlock()
	a.wg.Wait()
	return nil
}

func (a *Adapter) setStatus(st adapter.Status) {
	a.mu.Lock()
	a.status = st
	a.mu.Unlock()
	a.emit(adapter.Event{Kind: adapter.EventStatus})
}

// searchLoop searches now, every SearchEvery, and when asked to. A
// multicast search goes out of every IPv4 interface: on a host with more
// than one (Ethernet and Wi-Fi, a container bridge, the hotspot while
// pairing) the default interface may not be the lights' network.
func (a *Adapter) searchLoop(ctx context.Context, c *net.UDPConn) {
	var targets []*net.UDPAddr
	for _, s := range a.opts.SearchAddrs {
		if t, err := net.ResolveUDPAddr("udp4", s); err == nil {
			targets = append(targets, t)
		}
	}
	for {
		for _, t := range targets {
			if !t.IP.IsMulticast() {
				for range 2 { // UDP: send twice
					_, _ = c.WriteToUDP(searchMsg, t)
				}
				continue
			}
			for _, ip := range interfaceIPs() {
				a.wg.Go(func() { a.searchFrom(ctx, ip, t) })
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-a.opts.Clock.After(a.opts.SearchEvery):
		case <-a.searchNow:
		}
	}
}

// searchReplyWait is how long a search waits for replies; devices answer
// within about a second.
const searchReplyWait = 3 * time.Second

// searchFrom sends one multicast search out of the interface with ip and
// reads the replies.
func (a *Adapter) searchFrom(ctx context.Context, ip net.IP, target *net.UDPAddr) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
	if err != nil {
		return
	}
	defer func() { _ = c.Close() }()
	if err := setMulticastIF(c, ip); err != nil {
		return
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	for range 2 {
		_, _ = c.WriteToUDP(searchMsg, target)
	}
	_ = c.SetReadDeadline(time.Now().Add(searchReplyWait))
	a.readAdverts(c)
}

// interfaceIPs returns the first IPv4 address of every interface that is
// up, can multicast and isn't loopback.
func interfaceIPs() []net.IP {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []net.IP
	for _, ifi := range ifs {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, ad := range addrs {
			if n, ok := ad.(*net.IPNet); ok && n.IP.To4() != nil {
				out = append(out, n.IP.To4())
				break
			}
		}
	}
	return out
}

func (a *Adapter) readAdverts(c *net.UDPConn) {
	buf := make([]byte, 4096)
	for {
		n, _, err := c.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if ad, ok := parseAdvert(buf[:n]); ok {
			a.onAdvert(ad)
		}
	}
}

// onAdvert handles a device found on the LAN.
func (a *Adapter) onAdvert(ad advert) {
	a.mu.Lock()
	if a.ctx == nil || a.ctx.Err() != nil {
		a.mu.Unlock()
		return
	}
	d, added := a.devices[ad.ID]
	if !added {
		a.seen[ad.ID] = ad
		open := a.status.PermitJoin
		a.mu.Unlock()
		if open {
			a.add(ad.ID)
		}
		return
	}
	changed := a.update(d, ad)
	if d.addr != ad.Addr {
		d.addr = ad.Addr
		select {
		case d.wake <- struct{}{}:
		default:
		}
		if d.conn != nil {
			go d.conn.close() // reconnect at the new address
		}
	}
	start := !d.running
	d.running = true
	a.mu.Unlock()
	if changed {
		a.emit(adapter.Event{Kind: adapter.EventDevices})
	}
	if start {
		a.wg.Go(func() { a.connLoop(d) })
	}
}

// update applies an advert's model, firmware and methods to a device. The
// caller holds a.mu. It reports whether the device description changed.
func (a *Adapter) update(d *device, ad advert) bool {
	if ad.Model == "" || len(ad.Support) == 0 {
		return false
	}
	before := fmt.Sprint(d.dev)
	d.support, d.lights = ad.Support, lights(ad.Support)
	d.dev.Manufacturer, d.dev.Model, d.dev.Firmware = "Yeelight", ad.Model, ad.FW
	d.dev.PowerSource, d.dev.Interview = adapter.PowerMains, adapter.InterviewSuccessful
	d.dev.Capabilities = nil
	for _, l := range d.lights {
		d.dev.Capabilities = append(d.dev.Capabilities, l.capability(ad.Model, ad.Support))
	}
	d.dev.Supported = len(d.lights) > 0
	return fmt.Sprint(d.dev) != before
}

// add makes a found device one of the adapter's devices.
func (a *Adapter) add(id string) {
	a.mu.Lock()
	ad, ok := a.seen[id]
	if _, added := a.devices[id]; !ok || added {
		a.mu.Unlock()
		return
	}
	delete(a.seen, id)
	d := &device{dev: adapter.Device{ID: id}, props: map[string]string{}, stop: make(chan struct{}),
		wake: make(chan struct{}, 1), addr: ad.Addr, running: true, tokens: defaultBurst}
	a.update(d, ad)
	a.devices[id] = d
	a.order = append(a.order, id)
	supported := d.dev.Supported // an advert may change d.dev from here on
	a.mu.Unlock()
	a.opts.Logger.Info("yeelight added", "device", id, "model", ad.Model)
	a.emit(adapter.Event{Kind: adapter.EventJoined, DeviceID: id})
	a.emit(adapter.Event{Kind: adapter.EventDevices})
	a.emit(adapter.Event{Kind: adapter.EventInterview, DeviceID: id, Interview: adapter.InterviewSuccessful, Supported: supported})
	a.wg.Go(func() { a.connLoop(d) })
}

// connLoop keeps one connection to a device until it is removed or the
// adapter stops, reconnecting with backoff.
func (a *Adapter) connLoop(d *device) {
	ctx := a.ctx
	backoff := time.Second
	for {
		a.mu.Lock()
		addr := d.addr
		a.mu.Unlock()
		if a.session(ctx, d, addr) {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-d.stop:
			return
		case <-d.wake:
		case <-a.opts.Clock.After(backoff):
			backoff = min(backoff*2, maxBackoff)
		}
	}
}

// session connects once and serves the connection until it fails. It
// reports whether the device was online.
func (a *Adapter) session(ctx context.Context, d *device, addr string) bool {
	if addr == "" {
		return false
	}
	k, err := dial(ctx, addr, dialTimeout, func(p map[string]string) { a.onProps(d, p) })
	if err != nil {
		return false
	}
	a.mu.Lock()
	names := props(d.lights)
	a.mu.Unlock()
	raw, err := k.call(ctx, "get_prop", anyList(names), a.opts.RequestTimeout)
	var vals []string
	if err != nil || json.Unmarshal(raw, &vals) != nil {
		k.close()
		return false
	}
	p := map[string]string{}
	for i, n := range names {
		if i < len(vals) && vals[i] != "" {
			p[n] = vals[i]
		}
	}
	a.mu.Lock()
	d.conn, d.online = k, true
	a.mu.Unlock()
	a.emit(adapter.Event{Kind: adapter.EventAvailability, DeviceID: d.dev.ID, Available: true})
	a.onProps(d, p)

	// Heartbeat: a device that loses power doesn't close the connection.
	for alive := true; alive; {
		select {
		case <-ctx.Done():
			alive = false
		case <-d.stop:
			alive = false
		case <-k.done:
			alive = false
		case <-a.opts.Clock.After(a.opts.Heartbeat):
			if _, err := k.call(ctx, "get_prop", []any{"power"}, a.opts.RequestTimeout); err != nil {
				alive = false
			}
		}
	}
	k.close()
	a.mu.Lock()
	d.conn, d.online = nil, false
	a.mu.Unlock()
	if ctx.Err() == nil {
		a.emit(adapter.Event{Kind: adapter.EventAvailability, DeviceID: d.dev.ID, Available: false})
	}
	return true
}

func anyList(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// onProps merges reported properties and emits the lights' states.
func (a *Adapter) onProps(d *device, p map[string]string) {
	a.mu.Lock()
	for k, v := range p {
		d.props[k] = v
	}
	var values []adapter.Value
	for _, l := range d.lights {
		for _, c := range d.dev.Capabilities {
			if c.Key == l.key {
				values = append(values, l.value(d.props, c))
			}
		}
	}
	id := d.dev.ID
	a.mu.Unlock()
	if len(values) > 0 {
		a.emit(adapter.Event{Kind: adapter.EventState, DeviceID: id, Values: values})
	}
}

// PermitJoin opens pairing for seconds, or closes it with 0. While open,
// every Yeelight found on the LAN that isn't added yet is added.
func (a *Adapter) PermitJoin(ctx context.Context, seconds int) error {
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
		select {
		case a.searchNow <- struct{}{}:
		default:
		}
	}
	return nil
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

// Command sends a domain command to one light of a device.
func (a *Adapter) Command(ctx context.Context, cmd adapter.Command) error {
	a.mu.Lock()
	d, ok := a.devices[cmd.DeviceID]
	if !ok {
		a.mu.Unlock()
		return adapter.ErrUnknownDevice
	}
	var l light
	found := false
	for _, x := range d.lights {
		if x.key == cmd.Key {
			l, found = x, true
		}
	}
	k, support := d.conn, d.support
	on := d.props[l.prefix+"power"] == "on"
	a.mu.Unlock()
	if !found {
		return adapter.ErrUnknownDevice
	}
	if k == nil {
		return fmt.Errorf("%w: %s is not connected", adapter.ErrUnknownDevice, cmd.DeviceID)
	}
	calls, err := l.plan(cmd, support, on)
	if err != nil {
		return err
	}
	for _, c := range calls {
		if err := a.take(ctx, d); err != nil {
			return err
		}
		if _, err := k.call(ctx, c.method, c.params, a.opts.RequestTimeout); err != nil {
			var de *deviceError
			switch {
			case errors.As(err, &de):
				return fmt.Errorf("%w: %s: %w", adapter.ErrRejected, c.method, err)
			case errors.Is(err, context.DeadlineExceeded):
				return adapter.ErrTimeout
			}
			return fmt.Errorf("%w: %w", adapter.ErrUnknownDevice, err)
		}
	}
	return nil
}

// take waits for the device's rate limit: a burst of 10 calls, then one a second.
func (a *Adapter) take(ctx context.Context, d *device) error {
	deadline := a.opts.Clock.Now().Add(rateWait)
	for {
		a.mu.Lock()
		now := a.opts.Clock.Now()
		if !d.last.IsZero() {
			d.tokens = min(defaultBurst, d.tokens+float64(now.Sub(d.last))/float64(defaultRefill))
		}
		d.last = now
		if d.tokens >= 1 {
			d.tokens--
			a.mu.Unlock()
			return nil
		}
		wait := time.Duration((1 - d.tokens) * float64(defaultRefill))
		a.mu.Unlock()
		if now.Add(wait).After(deadline) {
			return adapter.ErrTimeout
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-a.opts.Clock.After(wait):
		}
	}
}

// RemoveDevice forgets a device and closes its connection. The device stays
// on the Wi-Fi; it is added again the next time pairing is open.
func (a *Adapter) RemoveDevice(_ context.Context, id string, _ bool) error {
	a.mu.Lock()
	d, ok := a.devices[id]
	if !ok {
		a.mu.Unlock()
		return nil
	}
	delete(a.devices, id)
	a.order = slices.DeleteFunc(a.order, func(x string) bool { return x == id })
	close(d.stop)
	if d.addr != "" && len(d.support) > 0 {
		a.seen[id] = advert{ID: id, Addr: d.addr, Model: d.dev.Model, FW: d.dev.Firmware, Support: d.support}
	}
	a.mu.Unlock()
	a.emit(adapter.Event{Kind: adapter.EventLeft, DeviceID: id})
	a.emit(adapter.Event{Kind: adapter.EventDevices})
	return nil
}
