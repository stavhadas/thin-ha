package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/version"
)

// WebSocket limits (ws-protocol.md §1, §6).
const (
	wsProtocol     = 1
	wsMaxFrame     = 64 << 10
	wsQueue        = 1000
	wsMaxSubs      = 20
	wsIdle         = 60 * time.Second
	wsWriteTimeout = 5 * time.Second
	wsRate         = 50 // commands per second

	closeProtocol = websocket.StatusCode(4400)
	wsAuthTimeout = 5 * time.Second

	closeUnauthenticated = websocket.StatusCode(4401)
	closeRevoked         = websocket.StatusCode(4403)
	closeIdle            = websocket.StatusCode(4408)
)

func (s *Server) addWS() {
	s.add(Route{Method: http.MethodGet, Path: API + "/ws", Role: RoleUser, OwnAuth: true, Handler: http.HandlerFunc(s.ws)})
}

// CloseConnections tells every WebSocket client the server is going away
// (shutdown, close code 1001). Call it before shutting the HTTP server down.
func (s *Server) CloseConnections() { s.wsCancel() }

type wsConn struct {
	s      *Server
	c      *websocket.Conn
	req    context.Context // the request's; Read uses it, since cancelling Read's context closes the socket
	ctx    context.Context // cancelled when the connection ends or the server shuts down
	cancel context.CancelFunc
	out    chan []byte
	touch  chan struct{}
	remote bool // came in on the remote listener
	wg     sync.WaitGroup

	// p and act are set once, before the hello, by the reader.
	p      service.Principal
	act    context.Context // ctx acting for p
	authed atomic.Bool

	mu        sync.Mutex
	subs      map[int64]*state.Sub
	window    time.Time
	windowCnt int
}

func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.opts.OriginPatterns})
	if err != nil {
		return // Accept has written the error response
	}
	c.SetReadLimit(wsMaxFrame)
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(s.wsCtx, cancel) //nolint:contextcheck // server shutdown is separate from the request
	defer stop()
	conn := &wsConn{s: s, c: c, req: r.Context(), ctx: ctx, cancel: cancel, out: make(chan []byte, wsQueue+wsMaxSubs+8),
		touch: make(chan struct{}, 1), remote: isRemote(r), subs: map[int64]*state.Sub{}}
	if cookie := sessionCookie(r); cookie != "" {
		p, ok := s.opts.Service.AuthenticateSession(cookie, isRemote(r))
		if !ok {
			cancel()
			_ = c.Close(closeUnauthenticated, "the session has ended")
			return
		}
		conn.become(p) //nolint:contextcheck // the connection carries its own context
	}
	conn.run() //nolint:contextcheck // the connection carries the request context in conn.req
}

func (w *wsConn) run() {
	defer w.cancel()
	w.wg.Add(2)
	go w.writer()
	go w.watchdog()
	if w.authed.Load() {
		w.welcome()
	} else {
		defer w.s.opts.Clock.AfterFunc(wsAuthTimeout, func() {
			if !w.authed.Load() {
				_ = w.c.Close(closeUnauthenticated, "no auth message within 5 s") // ends the reader
			}
		}).Stop()
	}
	w.reader()
	w.cancel()
	w.mu.Lock()
	for id, sub := range w.subs {
		sub.Close()
		delete(w.subs, id)
	}
	w.mu.Unlock()
	_ = w.c.CloseNow()
	w.wg.Wait()
}

// become sets who the connection acts for.
func (w *wsConn) become(p service.Principal) {
	w.p, w.act = p, service.WithPrincipal(w.ctx, p)
	w.authed.Store(true)
}

func (w *wsConn) user() map[string]string {
	return map[string]string{"id": w.p.UserID, "role": string(w.p.Role)}
}

// welcome sends the hello (§1.2) and closes the connection when its
// session or token ends, or when the user's role changes: the client then
// connects again and gets the new role.
func (w *wsConn) welcome() {
	w.send(map[string]any{"type": "hello", "protocol": wsProtocol, "api_version": 1,
		"server_version": version.String(), "user": w.user()})
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		select {
		case <-w.ctx.Done():
		case <-w.p.Done():
			if w.p.Revoked() {
				_ = w.c.Close(closeRevoked, "the session has ended")
			} else {
				_ = w.c.Close(websocket.StatusServiceRestart, "the user's role changed")
			}
		}
	}()
}

// authenticate handles a message sent before the connection is
// authenticated (§1.1). It reports whether to keep reading.
func (w *wsConn) authenticate(m wsMessage) bool {
	fail := func() []byte {
		b, _ := json.Marshal(map[string]any{"id": *m.ID, "type": "result", "ok": false,
			"error": map[string]any{"code": service.CodeUnauthenticated, "message": "authenticate first"}})
		return b
	}
	if m.Type != "auth" {
		return w.write(fail())
	}
	p, ok := w.s.opts.Service.AuthenticateToken(m.Token, w.remote)
	if !ok {
		w.write(fail())
		_ = w.c.Close(closeUnauthenticated, "unknown token")
		return false
	}
	w.become(p)
	w.send(map[string]any{"id": *m.ID, "type": "result", "ok": true, "data": map[string]any{"user": w.user()}})
	w.welcome()
	return true
}

func (w *wsConn) writer() {
	defer w.wg.Done()
	for {
		select {
		case <-w.ctx.Done():
			if w.s.wsCtx.Err() != nil {
				w.write([]byte(`{"type":"shutdown","reason":"restart"}`))
				_ = w.c.Close(websocket.StatusGoingAway, "server shutting down")
			}
			return
		case msg := <-w.out:
			if !w.write(msg) {
				_ = w.c.CloseNow() // ends the reader
				return
			}
		}
	}
}

func (w *wsConn) write(msg []byte) bool {
	ctx, cancel := context.WithTimeout(w.req, wsWriteTimeout)
	defer cancel()
	return w.c.Write(ctx, websocket.MessageText, msg) == nil
}

// watchdog closes a connection with no client message for 60 s (§1.3).
func (w *wsConn) watchdog() {
	defer w.wg.Done()
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-w.touch:
		case <-w.s.opts.Clock.After(wsIdle):
			_ = w.c.Close(closeIdle, "keep-alive timeout") // ends the reader
			return
		}
	}
}

// send queues a message; it reports false if the queue is full.
func (w *wsConn) send(v any) bool {
	b, err := json.Marshal(v)
	if err != nil {
		w.s.opts.Logger.Error("ws marshal failed", "err", err)
		return false
	}
	select {
	case w.out <- b:
		return true
	default:
		return false
	}
}

type wsMessage struct {
	ID      *int64          `json:"id"`
	Type    string          `json:"type"`
	Token   string          `json:"token"`
	Entity  string          `json:"entity"`
	Command string          `json:"command"`
	Params  map[string]any  `json:"params"`
	Seconds *int            `json:"seconds"`
	Sub     int64           `json:"sub"`
	Topics  []string        `json:"topics"`
	Filter  json.RawMessage `json:"filter"`
}

func (w *wsConn) reader() {
	for {
		typ, data, err := w.c.Read(w.req)
		if err != nil {
			return
		}
		select {
		case w.touch <- struct{}{}:
		default:
		}
		var m wsMessage
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if typ != websocket.MessageText || dec.Decode(&m) != nil || m.ID == nil || m.Type == "" {
			_ = w.c.Close(closeProtocol, "protocol error")
			return
		}
		if !w.authed.Load() {
			if !w.authenticate(m) {
				return
			}
			continue
		}
		w.s.opts.Service.Touch(w.p)
		m.Params, _ = number(m.Params).(map[string]any)
		if m.Type == "permit_join" {
			w.wg.Add(1)
			go func() { // waits for Z2M; don't block other messages
				defer w.wg.Done()
				w.handle(m)
			}()
			continue
		}
		w.handle(m)
	}
}

func (w *wsConn) handle(m wsMessage) {
	id := *m.ID
	data, err := w.dispatch(m)
	if err != nil {
		e := wsError(err)
		w.send(map[string]any{"id": id, "type": "result", "ok": false, "error": e})
		return
	}
	if data == sentMarker {
		return
	}
	if data == nil {
		data = map[string]any{}
	}
	w.send(map[string]any{"id": id, "type": "result", "ok": true, "data": data})
}

// wsError is the error object of a result (ws-protocol §2.2): the same code,
// message and errors[] as a REST problem.
func wsError(err error) map[string]any {
	var se *service.Error
	if !errors.As(err, &se) || se.Code == service.CodeInternal {
		return map[string]any{"code": service.CodeInternal, "message": "internal error"}
	}
	e := map[string]any{"code": se.Code, "message": se.Detail}
	if len(se.Fields) > 0 {
		fields := make([]map[string]string, 0, len(se.Fields))
		for _, f := range se.Fields {
			fields = append(fields, map[string]string{"path": f.Path, "code": f.Code, "message": f.Message})
		}
		e["errors"] = fields
	}
	return e
}

var errUnknownType = &service.Error{Code: "unknown_message_type", Detail: "unknown message type"}

func (w *wsConn) dispatch(m wsMessage) (any, error) {
	select {
	case <-w.p.Done(): // the close is on its way
		return nil, &service.Error{Code: service.CodeUnauthenticated, Detail: "the session has ended"}
	default:
	}
	ctx := w.act
	switch m.Type {
	case "ping":
		return nil, nil
	case "auth":
		return map[string]any{"user": w.user()}, nil
	case "command":
		if !w.allowCommand() {
			return nil, &service.Error{Code: service.CodeRateLimited, Detail: "more than 50 commands per second"}
		}
		if m.Command == "" {
			return nil, &service.Error{Code: service.CodeValidation, Detail: "command is required",
				Fields: []service.FieldError{{Path: "/command", Code: "required", Message: "command is required"}}}
		}
		acc, err := w.s.opts.Service.Command(ctx, m.Entity, m.Command, m.Params)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"accepted_at": ts(acc.At)}
		if len(acc.Notes) > 0 {
			out["notes"] = acc.Notes
		}
		return out, nil
	case "permit_join":
		if m.Seconds == nil || *m.Seconds == 0 {
			return map[string]any{"until": nil}, w.s.opts.Service.StopPermitJoin(ctx)
		}
		until, err := w.s.opts.Service.PermitJoin(ctx, *m.Seconds)
		if err != nil {
			return nil, err
		}
		return map[string]any{"until": ts(until)}, nil
	case "subscribe_states":
		return w.subscribeStates(*m.ID, m.Filter)
	case "subscribe_events":
		return w.subscribeEvents(ctx, *m.ID, m.Topics)
	case "unsubscribe":
		w.mu.Lock()
		sub, ok := w.subs[m.Sub]
		delete(w.subs, m.Sub)
		w.mu.Unlock()
		if !ok {
			return nil, &service.Error{Code: service.CodeNotFound, Detail: "no such subscription"}
		}
		sub.Close()
		return nil, nil
	}
	return nil, errUnknownType
}

// allowCommand applies the 50 per second limit (§3.3).
func (w *wsConn) allowCommand() bool {
	now := w.s.opts.Clock.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	if now.Sub(w.window) >= time.Second {
		w.window, w.windowCnt = now, 0
	}
	w.windowCnt++
	return w.windowCnt <= wsRate
}

func (w *wsConn) reserve(id int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.subs) >= wsMaxSubs {
		return &service.Error{Code: service.CodeValidation, Detail: "at most 20 subscriptions per connection"}
	}
	if _, dup := w.subs[id]; dup {
		return &service.Error{Code: service.CodeValidation, Detail: "duplicate id"}
	}
	return nil
}

func (w *wsConn) subscribeStates(id int64, raw json.RawMessage) (any, error) {
	if err := w.reserve(id); err != nil {
		return nil, err
	}
	var f struct {
		EntityIDs []string `json:"entity_ids"`
		AreaIDs   []string `json:"area_ids"`
		Domains   []string `json:"domains"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &f) != nil {
		return nil, &service.Error{Code: service.CodeValidation, Detail: "invalid filter",
			Fields: []service.FieldError{{Path: "/filter", Code: "type", Message: "filter must be an object of string arrays"}}}
	}
	snap, sub := w.s.opts.Service.SubscribeStates(wsQueue, service.EntityFilter{IDs: f.EntityIDs}, f.AreaIDs, f.Domains)
	entities := make([]map[string]any, 0, len(snap))
	for _, e := range snap {
		entities = append(entities, entityJSON(e))
	}
	// The result goes out before the first event: send it here, then pump.
	w.start(id, sub, map[string]any{"entities": entities})
	return sentMarker, nil
}

func (w *wsConn) subscribeEvents(ctx context.Context, id int64, topics []string) (any, error) {
	if err := w.reserve(id); err != nil {
		return nil, err
	}
	sub, ignored, err := w.s.opts.Service.SubscribeEvents(ctx, wsQueue, topics)
	if err != nil {
		return nil, err
	}
	data := map[string]any{}
	if len(ignored) > 0 {
		data["ignored_topics"] = ignored
	}
	w.start(id, sub, data)
	return sentMarker, nil
}

// sentMarker is returned by handlers whose result start already queued.
var sentMarker any = new(struct{})

// start sends the subscribe result and then forwards the subscription's
// events with gap-free seq numbers (§2.3).
func (w *wsConn) start(id int64, sub *state.Sub, data any) {
	w.mu.Lock()
	w.subs[id] = sub
	w.mu.Unlock()
	w.send(map[string]any{"id": id, "type": "result", "ok": true, "data": data})
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		seq := 0
		for ev := range sub.C() {
			seq++
			if !w.send(map[string]any{"type": "event", "sub": id, "seq": seq, "event": EventJSON(ev)}) {
				sub.Close()
				w.resync(id)
				return
			}
		}
		if sub.Overflowed() {
			w.resync(id)
		}
	}()
}

// resync closes a subscription that fell behind (§5).
func (w *wsConn) resync(id int64) {
	w.mu.Lock()
	delete(w.subs, id)
	w.mu.Unlock()
	if w.ctx.Err() == nil {
		w.send(map[string]any{"type": "resync_required", "sub": id, "reason": "slow_consumer"})
	}
}
