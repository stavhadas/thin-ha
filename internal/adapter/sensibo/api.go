package sensibo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// podFields are the pod fields one poll asks for (docs/spikes/S-6.md).
const podFields = "id,room,productModel,firmwareVersion,acState,measurements,connectionStatus,remoteCapabilities"

// maxBody caps a response; all three of the owner's pods with every field
// are about 19 KB.
const maxBody = 4 << 20

// Errors from the API client.
var (
	errAuth      = errors.New("sensibo refused the API key")
	errRateLimit = errors.New("sensibo rate limit")
)

// apiError is a reply the API refused, other than auth and rate limit.
type apiError struct {
	Status int
	Msg    string
}

func (e *apiError) Error() string { return fmt.Sprintf("sensibo http %d: %s", e.Status, e.Msg) }

// rateLimited carries how long Sensibo asked us to wait.
type rateLimited struct{ wait time.Duration }

func (e *rateLimited) Error() string {
	return fmt.Sprintf("sensibo rate limit, retry after %s", e.wait)
}
func (e *rateLimited) Unwrap() error { return errRateLimit }

// api is a minimal client of Sensibo's API v2. The key travels as a query
// parameter, as the API requires, so no error it returns contains the URL.
type api struct {
	base string
	hc   *http.Client
}

func newAPI(base string, hc *http.Client) *api {
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	c := *hc
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse } // stay on base
	return &api{base: strings.TrimRight(base, "/"), hc: &c}
}

// do sends one request and decodes the result field of the reply into out.
func (c *api) do(ctx context.Context, key, method, path string, q url.Values, body, out any) error {
	if q == nil {
		q = url.Values{}
	}
	q.Set("apiKey", key)
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path+"?"+q.Encode(), rd)
	if err != nil {
		return fmt.Errorf("sensibo %s %s: bad request", method, path)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the url.Error's text would carry the key
		}
		return fmt.Errorf("sensibo %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return fmt.Errorf("sensibo %s %s: %w", method, path, err)
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return errAuth
	case http.StatusTooManyRequests:
		wait := 2 * time.Second
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 && s <= 300 {
			wait = time.Duration(s) * time.Second
		}
		return &rateLimited{wait: wait}
	}
	var env struct {
		Status  any             `json:"status"`
		Result  json.RawMessage `json:"result"`
		Message string          `json:"message"`
		Reason  string          `json:"reason"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || resp.StatusCode >= 300 {
		msg := env.Message
		if msg == "" {
			msg = env.Reason
		}
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		return &apiError{Status: resp.StatusCode, Msg: msg}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(env.Result, out); err != nil {
		return fmt.Errorf("sensibo %s %s: %w", method, path, err)
	}
	return nil
}

// pod is one Sensibo device as the API reports it.
type pod struct {
	ID       string `json:"id"`
	Model    string `json:"productModel"`
	Firmware string `json:"firmwareVersion"`
	Room     struct {
		Name string `json:"name"`
	} `json:"room"`
	ACState      acState `json:"acState"`
	Measurements struct {
		Temperature *float64 `json:"temperature"`
		Humidity    *float64 `json:"humidity"`
	} `json:"measurements"`
	Connection struct {
		IsAlive bool `json:"isAlive"`
	} `json:"connectionStatus"`
	Remote struct {
		Modes map[string]modeCaps `json:"modes"`
	} `json:"remoteCapabilities"`
}

// acState is the state Sensibo holds for the AC, as JSON. It stays a map so
// fields the adapter doesn't know are sent back unchanged.
type acState map[string]any

func (s acState) on() bool            { b, _ := s["on"].(bool); return b }
func (s acState) str(k string) string { v, _ := s[k].(string); return v }

// target returns the target temperature in °C.
func (s acState) target() (float64, bool) {
	t, ok := s["targetTemperature"].(float64)
	if !ok {
		return 0, false
	}
	if s.str("temperatureUnit") == "F" {
		t = math.Round((t-32)*5/9*2) / 2
	}
	return t, true
}

// clone copies the state for a change, without the read-only timestamp.
func (s acState) clone() acState {
	out := acState{}
	for k, v := range s {
		if k != "timestamp" {
			out[k] = v
		}
	}
	return out
}

// modeCaps is what the AC's remote can do in one mode.
type modeCaps struct {
	Temperatures map[string]struct {
		Values []float64 `json:"values"`
	} `json:"temperatures"`
	FanLevels       []string `json:"fanLevels"`
	Swing           []string `json:"swing"`
	HorizontalSwing []string `json:"horizontalSwing"`
	Light           []string `json:"light"`
}

// celsius returns the mode's settable temperatures in °C.
func (m modeCaps) celsius() []float64 {
	if t, ok := m.Temperatures["C"]; ok {
		return t.Values
	}
	return nil
}

// pods lists every pod of the account.
func (c *api) pods(ctx context.Context, key string) ([]pod, error) {
	var out []pod
	err := c.do(ctx, key, http.MethodGet, "/users/me/pods", url.Values{"fields": {podFields}}, nil, &out)
	return out, err
}

// setState sends a whole AC state; Sensibo replies with the state it set.
func (c *api) setState(ctx context.Context, key, podID string, st acState) (acState, error) {
	var out struct {
		Status        string  `json:"status"`
		FailureReason any     `json:"failureReason"`
		ACState       acState `json:"acState"`
	}
	err := c.do(ctx, key, http.MethodPost, "/pods/"+url.PathEscape(podID)+"/acStates", nil, map[string]any{"acState": st}, &out)
	if err != nil {
		return acState{}, err
	}
	if out.Status != "" && !strings.EqualFold(out.Status, "Success") {
		return acState{}, &apiError{Status: http.StatusOK, Msg: fmt.Sprintf("%s (%v)", out.Status, out.FailureReason)}
	}
	return out.ACState, nil
}
