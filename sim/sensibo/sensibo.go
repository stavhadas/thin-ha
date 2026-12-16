// Package sensibo is a fake of Sensibo's cloud API v2 for tests and the
// simulator: the pod list and AC state changes, an API key, a rate limit
// and outages, modelled on what docs/spikes/S-6.md recorded.
package sensibo

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Pod is one fake Sensibo pod.
type Pod struct {
	ID          string
	Room        string
	Model       string
	Alive       bool
	Temperature float64
	Humidity    float64
	State       map[string]any
	Modes       map[string]any
}

// SkyModes is the remote capabilities of a typical Sky: five modes, four
// fan levels, two swing positions and a display light.
func SkyModes() map[string]any {
	temps := func(lo, hi int) map[string]any {
		var v []any
		for t := lo; t <= hi; t++ {
			v = append(v, float64(t))
		}
		return map[string]any{"C": map[string]any{"isNative": true, "values": v}}
	}
	mode := func(t map[string]any) map[string]any {
		return map[string]any{"temperatures": t, "fanLevels": []any{"low", "medium", "high", "auto"},
			"swing": []any{"stopped", "rangeFull"}, "light": []any{"on", "off"}}
	}
	return map[string]any{"cool": mode(temps(16, 30)), "heat": mode(temps(16, 30)), "dry": mode(temps(16, 30)),
		"fan": mode(temps(16, 30)), "auto": mode(map[string]any{})}
}

// NewPod returns a Sky that is online, off, in heat mode at 23 °C.
func NewPod(id, room string) *Pod {
	return &Pod{ID: id, Room: room, Model: "skyv2", Alive: true, Temperature: 21.5, Humidity: 50,
		State: map[string]any{"on": false, "mode": "heat", "targetTemperature": 23.0, "temperatureUnit": "C",
			"fanLevel": "auto", "swing": "stopped", "light": "on"},
		Modes: SkyModes()}
}

// Server is the fake API.
type Server struct {
	mu      sync.Mutex
	key     string
	pods    []*Pod
	limited int  // the next requests answered 429
	down    bool // answer 503
	posts   []map[string]any
	srv     *http.Server
	ln      net.Listener
}

// NewServer returns a fake API that accepts key.
func NewServer(key string, pods ...*Pod) *Server {
	return &Server{key: key, pods: pods}
}

// Start serves on 127.0.0.1 until Stop.
func (s *Server) Start(ctx context.Context) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.ln = ln
	s.srv = &http.Server{Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = s.srv.Serve(ln) }()
	return nil
}

// Stop shuts the server down.
func (s *Server) Stop() {
	if s.srv != nil {
		_ = s.srv.Close()
	}
}

// BaseURL is the API base to give the adapter.
func (s *Server) BaseURL() string { return "http://" + s.ln.Addr().String() + "/api/v2" }

// Add puts another pod on the account.
func (s *Server) Add(p *Pod) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pods = append(s.pods, p)
}

// Pod returns a copy of a pod's state.
func (s *Server) Pod(id string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.pods {
		if p.ID == id {
			return maps.Clone(p.State)
		}
	}
	return nil
}

// SetAlive sets whether a pod is connected to Sensibo.
func (s *Server) SetAlive(id string, alive bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.pods {
		if p.ID == id {
			p.Alive = alive
		}
	}
}

// SetReading sets a pod's temperature and humidity.
func (s *Server) SetReading(id string, temp, hum float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.pods {
		if p.ID == id {
			p.Temperature, p.Humidity = temp, hum
		}
	}
}

// RateLimit answers the next n requests with 429.
func (s *Server) RateLimit(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limited = n
}

// SetDown makes the API answer 503 (true) or work again.
func (s *Server) SetDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
}

// Posts returns the AC states sent so far.
func (s *Server) Posts() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]any(nil), s.posts...)
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.down:
		reply(w, http.StatusServiceUnavailable, map[string]any{"status": "error", "message": "down"})
		return
	case s.limited > 0:
		s.limited--
		w.Header().Set("Retry-After", "2")
		reply(w, http.StatusTooManyRequests, map[string]any{"status": 429, "message": "API Limit exceeded."})
		return
	case r.URL.Query().Get("apiKey") != s.key:
		reply(w, http.StatusUnauthorized, map[string]any{"status": "error", "message": "bad key"})
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v2")
	switch {
	case r.Method == http.MethodGet && path == "/users/me/pods":
		out := make([]any, 0, len(s.pods))
		for _, p := range s.pods {
			out = append(out, map[string]any{"id": p.ID, "room": map[string]any{"name": p.Room}, "productModel": p.Model,
				"firmwareVersion": "SKY30047", "acState": p.State,
				"measurements":       map[string]any{"temperature": p.Temperature, "humidity": p.Humidity},
				"connectionStatus":   map[string]any{"isAlive": p.Alive},
				"remoteCapabilities": map[string]any{"modes": p.Modes}})
		}
		reply(w, http.StatusOK, map[string]any{"status": "success", "result": out})
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/pods/") && strings.HasSuffix(path, "/acStates"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/pods/"), "/acStates")
		var body struct {
			ACState map[string]any `json:"acState"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ACState == nil {
			reply(w, http.StatusBadRequest, map[string]any{"status": "error", "message": "bad body"})
			return
		}
		p, err := s.find(id)
		if err != nil {
			reply(w, http.StatusNotFound, map[string]any{"status": "error", "message": err.Error()})
			return
		}
		s.posts = append(s.posts, maps.Clone(body.ACState))
		if !p.Alive {
			reply(w, http.StatusOK, map[string]any{"status": "success", "result": map[string]any{"status": "Failed",
				"failureReason": "PodOffline", "acState": p.State}})
			return
		}
		maps.Copy(p.State, body.ACState)
		reply(w, http.StatusOK, map[string]any{"status": "success", "result": map[string]any{"status": "Success",
			"acState": p.State, "reason": "UserAPI"}})
	default:
		reply(w, http.StatusNotFound, map[string]any{"status": "error", "message": "no such path"})
	}
}

func (s *Server) find(id string) (*Pod, error) {
	for _, p := range s.pods {
		if p.ID == id {
			return p, nil
		}
	}
	return nil, errors.New("no such pod")
}
