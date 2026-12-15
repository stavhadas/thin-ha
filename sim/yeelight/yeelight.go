// Package yeelight is a fake Yeelight for tests and the simulator: a device
// that speaks the LAN protocol (JSON lines over TCP, "props" notifications)
// and a responder that answers discovery searches the way real devices do
// (docs/spikes/S-5.md). It listens on 127.0.0.1 only.
package yeelight

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Supported method lists of the models the owner has (S-5 inventory).
var (
	SupportCeilb = strings.Fields("get_prop set_default set_power toggle set_bright set_scene cron_add cron_get cron_del " +
		"start_cf stop_cf set_adjust adjust_bright set_name set_ct_abx adjust_ct bg_set_rgb bg_set_hsv bg_set_ct_abx " +
		"bg_start_cf bg_stop_cf set_scene_bundle bg_set_default bg_set_power bg_set_bright bg_set_adjust bg_adjust_bright " +
		"bg_adjust_color bg_adjust_ct bg_toggle dev_toggle")
	SupportColor4 = strings.Fields("get_prop set_default set_power toggle set_bright set_scene cron_add cron_get cron_del " +
		"start_cf stop_cf set_ct_abx adjust_ct set_name set_adjust adjust_bright adjust_color set_rgb set_hsv set_music " +
		"udp_sess_new udp_sess_keep_alive udp_chroma_sess_new")
)

// Device is one fake Yeelight.
type Device struct {
	ID      string // "0x00000000267f5344"
	Model   string
	FW      string
	Support []string

	mu    sync.Mutex
	props map[string]string
	ln    net.Listener
	conns map[net.Conn]bool
	calls []string
	fail  map[string]string // method → error message
	wg    sync.WaitGroup
}

// NewDevice returns a device of a model ("ceilb", "color4", or any other
// with a plain dimmable light), switched off.
func NewDevice(id, model string) *Device {
	d := &Device{ID: id, Model: model, FW: "1", conns: map[net.Conn]bool{}, fail: map[string]string{},
		props: map[string]string{"power": "off", "bright": "50", "ct": "4000", "color_mode": "2", "rgb": "16777215", "hue": "0", "sat": "0"}}
	switch model {
	case "ceilb":
		d.FW, d.Support = "11", slices.Clone(SupportCeilb)
		for k, v := range map[string]string{"bg_power": "off", "bg_bright": "50", "bg_ct": "4000", "bg_lmode": "2",
			"bg_rgb": "16731498", "bg_hue": "0", "bg_sat": "0", "active_mode": "0", "nl_br": "0", "main_power": "off"} {
			d.props[k] = v
		}
	case "color4":
		d.FW, d.Support = "39", slices.Clone(SupportColor4)
	default:
		d.Support = []string{"get_prop", "set_power", "toggle", "set_bright"}
	}
	return d
}

// Start listens on a free local port. A stopped device can start again; it
// then gets a new port, like a device that rejoined with a new address.
func (d *Device) Start(ctx context.Context) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.ln = ln
	d.mu.Unlock()
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			d.mu.Lock()
			d.conns[c] = true
			d.mu.Unlock()
			d.wg.Add(1)
			go func() {
				defer d.wg.Done()
				d.serve(c)
			}()
		}
	}()
	return nil
}

// Stop closes the listener and every connection, like a device losing
// power, and waits for its goroutines.
func (d *Device) Stop() {
	d.mu.Lock()
	if d.ln != nil {
		_ = d.ln.Close()
		d.ln = nil
	}
	for c := range d.conns {
		_ = c.Close()
	}
	d.mu.Unlock()
	d.wg.Wait()
}

// Addr is the device's host:port, "" while stopped.
func (d *Device) Addr() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ln == nil {
		return ""
	}
	return d.ln.Addr().String()
}

// Prop returns one property.
func (d *Device) Prop(name string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.props[name]
}

// Calls returns the methods received, in order.
func (d *Device) Calls() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.calls)
}

// Fail makes a method answer with an error ("" clears it).
func (d *Device) Fail(method, message string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if message == "" {
		delete(d.fail, method)
	} else {
		d.fail[method] = message
	}
}

// Set changes properties as if done at the device (a wall switch, the
// vendor app) and pushes them to every connection.
func (d *Device) Set(props map[string]string) {
	d.mu.Lock()
	for k, v := range props {
		d.props[k] = v
	}
	d.mu.Unlock()
	d.notify(props)
}

// Advert is the discovery reply (and NOTIFY body) the device sends.
func (d *Device) Advert(notify bool) []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	addr := ""
	if d.ln != nil {
		addr = d.ln.Addr().String()
	}
	var b strings.Builder
	if notify {
		b.WriteString("NOTIFY * HTTP/1.1\r\nHost: 239.255.255.250:1982\r\nNTS: ssdp:alive\r\n")
	} else {
		b.WriteString("HTTP/1.1 200 OK\r\nCache-Control: max-age=3600\r\nDate: \r\nExt: \r\n")
	}
	fmt.Fprintf(&b, "Location: yeelight://%s\r\nServer: POSIX UPnP/1.0 YGLC/1\r\nid: %s\r\nmodel: %s\r\nfw_ver: %s\r\nsupport: %s\r\n",
		addr, d.ID, d.Model, d.FW, strings.Join(d.Support, " "))
	for _, k := range []string{"power", "bright", "color_mode", "ct", "rgb", "hue", "sat"} {
		fmt.Fprintf(&b, "%s: %s\r\n", k, d.props[k])
	}
	b.WriteString("name: \r\n")
	return []byte(b.String())
}

type request struct {
	ID     int    `json:"id"`
	Method string `json:"method"`
	Params []any  `json:"params"`
}

func (d *Device) serve(c net.Conn) {
	defer func() {
		d.mu.Lock()
		delete(d.conns, c)
		d.mu.Unlock()
		_ = c.Close()
	}()
	sc := bufio.NewScanner(c)
	for sc.Scan() {
		var req request
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			d.write(c, map[string]any{"id": 0, "error": map[string]any{"code": -1, "message": "invalid command"}})
			continue
		}
		result, changed, errMsg := d.handle(req)
		if errMsg != "" {
			d.write(c, map[string]any{"id": req.ID, "error": map[string]any{"code": -1, "message": errMsg}})
			continue
		}
		d.write(c, map[string]any{"id": req.ID, "result": result})
		if len(changed) > 0 {
			d.notify(changed)
		}
	}
}

func (d *Device) write(c net.Conn, v any) {
	b, _ := json.Marshal(v)
	_, _ = c.Write(append(b, '\r', '\n'))
}

func (d *Device) notify(props map[string]string) {
	params := map[string]any{}
	for k, v := range props {
		if n, err := strconv.Atoi(v); err == nil && k != "power" && !strings.HasSuffix(k, "_power") {
			params[k] = n // real devices send numbers in notifications
		} else {
			params[k] = v
		}
	}
	b, _ := json.Marshal(map[string]any{"method": "props", "params": params})
	d.mu.Lock()
	defer d.mu.Unlock()
	for c := range d.conns {
		_, _ = c.Write(append(b, '\r', '\n'))
	}
}

// handle runs one request and returns its result, the properties it
// changed, or an error message.
func (d *Device) handle(req request) ([]any, map[string]string, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, req.Method)
	if msg := d.fail[req.Method]; msg != "" {
		return nil, nil, msg
	}
	if !slices.Contains(d.Support, req.Method) {
		return nil, nil, "method not supported"
	}
	if req.Method == "get_prop" {
		out := make([]any, len(req.Params))
		for i, p := range req.Params {
			s, _ := p.(string)
			out[i] = d.props[s]
		}
		return out, nil, ""
	}
	prefix, method := "", req.Method
	if strings.HasPrefix(method, "bg_") {
		prefix, method = "bg_", strings.TrimPrefix(method, "bg_")
	}
	power := prefix + "power"
	mode := "color_mode"
	if prefix == "bg_" {
		mode = "bg_lmode"
	}
	arg := func(i int) (int, bool) {
		if i >= len(req.Params) {
			return 0, false
		}
		f, ok := req.Params[i].(float64)
		return int(f), ok
	}
	changed := map[string]string{}
	set := func(k, v string) {
		if d.props[k] != v {
			d.props[k] = v
			changed[k] = v
		}
	}
	switch method {
	case "set_power":
		s, _ := req.Params[0].(string)
		if s != "on" && s != "off" {
			return nil, nil, "invalid params"
		}
		set(power, s)
	case "toggle":
		set(power, map[string]string{"on": "off", "off": "on"}[d.props[power]])
	case "set_bright":
		b, ok := arg(0)
		if !ok || b < 1 || b > 100 {
			return nil, nil, "invalid params"
		}
		if d.props[power] != "on" {
			return nil, nil, "light is off" // the fake is strict: set values only while on
		}
		set(prefix+"bright", strconv.Itoa(b))
	case "set_ct_abx":
		k, ok := arg(0)
		if !ok || k < 1700 || k > 6500 {
			return nil, nil, "invalid params"
		}
		if d.props[power] != "on" {
			return nil, nil, "light is off"
		}
		set(prefix+"ct", strconv.Itoa(k))
		set(mode, "2")
	case "set_rgb":
		v, ok := arg(0)
		if !ok || v < 0 || v > 0xffffff {
			return nil, nil, "invalid params"
		}
		if d.props[power] != "on" {
			return nil, nil, "light is off"
		}
		set(prefix+"rgb", strconv.Itoa(v))
		set(mode, "1")
	default:
		return nil, nil, "method not supported"
	}
	if prefix == "" && d.Model == "ceilb" {
		if p, ok := changed["power"]; ok {
			changed["main_power"] = p
			d.props["main_power"] = p
		}
	}
	return []any{"ok"}, changed, ""
}

// Responder answers discovery searches for its devices on a local UDP port.
type Responder struct {
	conn *net.UDPConn
	mu   sync.Mutex
	devs []*Device
	done chan struct{}
}

// NewResponder starts a responder for devs.
func NewResponder(devs ...*Device) (*Responder, error) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	r := &Responder{conn: c, devs: devs, done: make(chan struct{})}
	go r.serve()
	return r, nil
}

// Addr is where to send searches.
func (r *Responder) Addr() string { return r.conn.LocalAddr().String() }

// Add makes another device discoverable.
func (r *Responder) Add(d *Device) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.devs = append(r.devs, d)
}

// Close stops the responder.
func (r *Responder) Close() {
	_ = r.conn.Close()
	<-r.done
}

func (r *Responder) serve() {
	defer close(r.done)
	buf := make([]byte, 2048)
	for {
		n, from, err := r.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if !strings.HasPrefix(string(buf[:n]), "M-SEARCH") || !strings.Contains(string(buf[:n]), "wifi_bulb") {
			continue
		}
		r.mu.Lock()
		devs := slices.Clone(r.devs)
		r.mu.Unlock()
		for _, d := range devs {
			if d.Addr() != "" { // a stopped device doesn't answer
				_, _ = r.conn.WriteToUDP(d.Advert(false), from)
			}
		}
	}
}
