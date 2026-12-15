package yeelight

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// advert is a discovery reply or NOTIFY from a device.
type advert struct {
	ID      string // "0x00000000267f5344"
	Addr    string // host:port of the LAN protocol
	Model   string
	FW      string
	Support []string
}

// parseAdvert reads a discovery reply or NOTIFY. ok is false for anything
// that isn't a Yeelight advert.
func parseAdvert(b []byte) (advert, bool) {
	h := map[string]string{}
	for _, line := range strings.Split(string(b), "\r\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			h[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	addr, ok := strings.CutPrefix(h["location"], "yeelight://")
	id, idOK := normalizeID(h["id"])
	if !ok || !idOK || addr == "" {
		return advert{}, false
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return advert{}, false
	}
	return advert{ID: id, Addr: addr, Model: h["model"], FW: h["fw_ver"], Support: strings.Fields(h["support"])}, true
}

// normalizeID turns a device id into the registry's form: "0x" and 16
// lowercase hex digits (entity-model §1.1).
func normalizeID(s string) (string, bool) {
	n, err := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(s), "0x"), 16, 64)
	if err != nil || n == 0 {
		return "", false
	}
	return fmt.Sprintf("0x%016x", n), true
}

// searchMsg is the discovery request (Yeelight LAN spec §3.1).
var searchMsg = []byte("M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1982\r\nMAN: \"ssdp:discover\"\r\nST: wifi_bulb\r\n")

// errConnClosed: the connection went away before the reply.
var errConnClosed = errors.New("connection closed")

// deviceError is an error the device answered with.
type deviceError struct{ msg string }

func (e *deviceError) Error() string { return "device error: " + e.msg }

type reply struct {
	result json.RawMessage
	err    error
}

// conn is one TCP connection to a device. Replies are matched to requests by
// id; "props" notifications go to onProps.
type conn struct {
	c       net.Conn
	onProps func(map[string]string)

	wmu     sync.Mutex // serializes writes
	mu      sync.Mutex
	next    int
	pending map[int]chan reply
	closed  bool
	done    chan struct{}
}

func dial(ctx context.Context, addr string, timeout time.Duration, onProps func(map[string]string)) (*conn, error) {
	d := net.Dialer{Timeout: timeout}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	k := &conn{c: c, onProps: onProps, pending: map[int]chan reply{}, done: make(chan struct{})}
	go k.read()
	return k, nil
}

// read handles incoming lines until the connection fails, then fails every
// pending request.
func (k *conn) read() {
	defer func() {
		k.mu.Lock()
		k.closed = true
		for id, ch := range k.pending {
			ch <- reply{err: errConnClosed}
			delete(k.pending, id)
		}
		k.mu.Unlock()
		close(k.done)
	}()
	sc := bufio.NewScanner(k.c)
	sc.Buffer(make([]byte, 4096), 64*1024)
	for sc.Scan() {
		var m struct {
			ID     *int            `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
			Method string                     `json:"method"`
			Params map[string]json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.Method == "props" {
			k.onProps(propStrings(m.Params))
			continue
		}
		if m.ID == nil {
			continue
		}
		k.mu.Lock()
		ch, ok := k.pending[*m.ID]
		delete(k.pending, *m.ID)
		k.mu.Unlock()
		if !ok {
			continue
		}
		r := reply{result: m.Result}
		if m.Error != nil {
			r.err = &deviceError{msg: m.Error.Message}
		}
		ch <- r
	}
}

// propStrings turns notification values (strings or numbers) into the
// strings get_prop returns.
func propStrings(raw map[string]json.RawMessage) map[string]string {
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		var s string
		if json.Unmarshal(v, &s) == nil {
			out[k] = s
			continue
		}
		var n json.Number
		if json.Unmarshal(v, &n) == nil {
			out[k] = n.String()
		}
	}
	return out
}

// call sends one request and waits for its reply.
func (k *conn) call(ctx context.Context, method string, params []any, timeout time.Duration) (json.RawMessage, error) {
	if params == nil {
		params = []any{}
	}
	ch := make(chan reply, 1)
	k.mu.Lock()
	if k.closed {
		k.mu.Unlock()
		return nil, errConnClosed
	}
	k.next++
	id := k.next
	k.pending[id] = ch
	k.mu.Unlock()
	cleanup := func() {
		k.mu.Lock()
		delete(k.pending, id)
		k.mu.Unlock()
	}

	b, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params}) // strings and numbers always marshal
	k.wmu.Lock()
	_ = k.c.SetWriteDeadline(time.Now().Add(timeout))
	_, err := k.c.Write(append(b, '\r', '\n'))
	k.wmu.Unlock()
	if err != nil {
		cleanup()
		_ = k.c.Close()
		return nil, err
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case r := <-ch:
		return r.result, r.err
	case <-t.C:
		cleanup()
		return nil, context.DeadlineExceeded
	case <-ctx.Done():
		cleanup()
		return nil, ctx.Err()
	}
}

func (k *conn) close() {
	_ = k.c.Close()
	<-k.done
}
