// Spike S-6: what Sensibo's cloud API v2 gives a hub (docs/spikes/S-6.md).
//
// Read-only unless -patch is given. The API key comes from $SENSIBO_API_KEY
// or -key-file and is never printed; account-identifying fields (MAC, serial,
// SSID, IP, location, e-mail) are redacted in everything written.
//
//	go run . -out s6-report.json               # inventory, latency, headers
//	go run . -watch 10m -every 30s             # how state and readings change
//	go run . -patch '<pod>:targetTemperature=24' # one command, then read back
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const base = "https://home.sensibo.com/api/v2"

var (
	keyFile = flag.String("key-file", "", "file holding the API key (default: $SENSIBO_API_KEY, else ~/.sensibo-key)")
	out     = flag.String("out", "s6-report.json", "report file (redacted)")
	watch   = flag.Duration("watch", 0, "poll for this long and print changes")
	every   = flag.Duration("every", 30*time.Second, "poll interval for -watch")
	patch   = flag.String("patch", "", "send one change: <podID>:<property>=<JSON value>")
)

type client struct {
	key string
	hc  *http.Client
	log []call
}

type call struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Status  int               `json:"status"`
	Millis  int64             `json:"ms"`
	Bytes   int               `json:"bytes"`
	Headers map[string]string `json:"headers,omitempty"`
}

func (c *client) do(method, path string, q url.Values, body any) (json.RawMessage, error) {
	if q == nil {
		q = url.Values{}
	}
	q.Set("apiKey", c.key)
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, base+path+"?"+q.Encode(), rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	t0 := time.Now()
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, errors.New(strings.ReplaceAll(err.Error(), c.key, "<key>"))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	cl := call{Method: method, Path: path, Status: resp.StatusCode, Millis: time.Since(t0).Milliseconds(), Bytes: len(raw), Headers: map[string]string{}}
	for k, v := range resp.Header {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "rate") || strings.HasPrefix(lk, "x-") || lk == "retry-after" || lk == "server" || lk == "content-encoding" {
			cl.Headers[k] = strings.Join(v, ",")
		}
	}
	c.log = append(c.log, cl)
	var env struct {
		Status string          `json:"status"`
		Result json.RawMessage `json:"result"`
		Reason string          `json:"reason"`
		Msg    string          `json:"message"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s: http %d: %.300s", method, path, resp.StatusCode, raw)
	}
	return env.Result, nil
}

var secretKeys = []string{"mac", "serial", "ssid", "ip", "email", "username", "location", "latlon", "qrid", "token", "apikey", "address", "firstname", "lastname", "user", "id_"}

func redact(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			lk := strings.ToLower(k)
			_, isObj := x.(map[string]any)
			if secret(lk) && (!isObj || lk == "location" || lk == "user") {
				t[k] = "<redacted>"
				continue
			}
			t[k] = redact(x)
		}
	case []any:
		for i := range t {
			t[i] = redact(t[i])
		}
	}
	return v
}

func secret(k string) bool {
	for _, s := range secretKeys {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

func readKey() (string, error) {
	if k := strings.TrimSpace(os.Getenv("SENSIBO_API_KEY")); k != "" && *keyFile == "" {
		return k, nil
	}
	f := *keyFile
	if f == "" {
		h, _ := os.UserHomeDir()
		f = filepath.Join(h, ".sensibo-key")
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return "", fmt.Errorf("no API key: set SENSIBO_API_KEY or create %s (%w)", f, err)
	}
	return strings.TrimSpace(string(b)), nil
}

type pod struct {
	ID       string `json:"id"`
	Model    string `json:"productModel"`
	Firmware string `json:"firmwareVersion"`
	Room     struct {
		Name string `json:"name"`
	} `json:"room"`
	ACState      map[string]any `json:"acState"`
	Measurements map[string]any `json:"measurements"`
	Conn         map[string]any `json:"connectionStatus"`
	Remote       struct {
		Modes map[string]any `json:"modes"`
	} `json:"remoteCapabilities"`
}

func main() {
	flag.Parse()
	key, err := readKey()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	c := &client{key: key, hc: &http.Client{Timeout: 20 * time.Second}}
	report := map[string]any{"started": time.Now().Format(time.RFC3339)}

	res, err := c.do("GET", "/users/me/pods", url.Values{"fields": {"*"}}, nil)
	if err != nil {
		fail(err)
	}
	var full []any
	_ = json.Unmarshal(res, &full)
	var pods []pod
	_ = json.Unmarshal(res, &pods)
	for _, p := range pods {
		fmt.Printf("pod %s  model=%s fw=%s room=%q\n", p.ID, p.Model, p.Firmware, p.Room.Name)
		fmt.Printf("  connection: %s\n", js(p.Conn))
		fmt.Printf("  acState:    %s\n", js(p.ACState))
		fmt.Printf("  readings:   %s\n", js(p.Measurements))
		modes := keys(p.Remote.Modes)
		fmt.Printf("  modes:      %v\n", modes)
		for _, m := range modes {
			fmt.Printf("    %-5s %s\n", m, js(p.Remote.Modes[m]))
		}
		h, err := c.do("GET", "/pods/"+p.ID+"/acStates", url.Values{"limit": {"5"}}, nil)
		if err == nil {
			report["history_"+p.ID] = redact(decode(h))
			fmt.Printf("  last changes: %s\n", summarizeHistory(h))
		} else {
			fmt.Println("  history:", err)
		}
	}
	report["pods"] = redact(full)

	if *patch != "" {
		report["patch"] = doPatch(c, *patch)
	}
	if *watch > 0 {
		report["watch"] = doWatch(c, *watch, *every)
	}

	report["calls"] = c.log
	b, _ := json.MarshalIndent(report, "", "  ")
	if strings.Contains(string(b), key) {
		fail(errors.New("refusing to write: report contains the key"))
	}
	if err := os.WriteFile(*out, b, 0o600); err != nil {
		fail(err)
	}
	fmt.Println("\nreport:", *out)
	for _, cl := range c.log {
		fmt.Printf("  %s %-34s %d %5d ms %6d B %v\n", cl.Method, cl.Path, cl.Status, cl.Millis, cl.Bytes, cl.Headers)
	}
}

func doPatch(c *client, spec string) map[string]any {
	podID, rest, ok := strings.Cut(spec, ":")
	prop, val, ok2 := strings.Cut(rest, "=")
	if !ok || !ok2 {
		fail(errors.New("-patch wants <podID>:<property>=<JSON value>"))
	}
	var v any
	if err := json.Unmarshal([]byte(val), &v); err != nil {
		v = val // bare string such as cool
	}
	r := map[string]any{"pod": podID, "property": prop, "value": v}
	t0 := time.Now()
	res, err := c.do("PATCH", "/pods/"+podID+"/acStates/"+prop, nil, map[string]any{"newValue": v})
	r["ms"] = time.Since(t0).Milliseconds()
	if err != nil {
		r["error"] = err.Error()
		fmt.Println("patch:", err)
		return r
	}
	r["result"] = redact(decode(res))
	fmt.Printf("patch %s=%v: %d ms\n  %s\n", prop, v, r["ms"], res)
	time.Sleep(3 * time.Second)
	if h, err := c.do("GET", "/pods/"+podID+"/acStates", url.Values{"limit": {"1"}}, nil); err == nil {
		r["after"] = redact(decode(h))
		fmt.Println("  read back:", summarizeHistory(h))
	}
	return r
}

func doWatch(c *client, d, every time.Duration) []map[string]any {
	var seen []map[string]any
	last := map[string]string{}
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		res, err := c.do("GET", "/users/me/pods", url.Values{"fields": {"id,acState,measurements,connectionStatus"}}, nil)
		now := time.Now().Format("15:04:05")
		if err != nil {
			fmt.Println(now, "poll:", err)
			seen = append(seen, map[string]any{"t": now, "error": err.Error()})
		} else {
			var ps []pod
			_ = json.Unmarshal(res, &ps)
			for _, p := range ps {
				m := p.Measurements
				line := fmt.Sprintf("on=%v mode=%v target=%v fan=%v | T=%v H=%v ago=%v | alive=%v",
					p.ACState["on"], p.ACState["mode"], p.ACState["targetTemperature"], p.ACState["fanLevel"],
					m["temperature"], m["humidity"], dig(m, "time", "secondsAgo"), p.Conn["isAlive"])
				if line != last[p.ID] {
					fmt.Println(now, p.ID, line)
					last[p.ID] = line
				}
				seen = append(seen, map[string]any{"t": now, "pod": p.ID, "state": line})
			}
		}
		time.Sleep(every)
	}
	return seen
}

func summarizeHistory(raw json.RawMessage) string {
	var hs []map[string]any
	_ = json.Unmarshal(raw, &hs)
	var parts []string
	for _, h := range hs {
		parts = append(parts, fmt.Sprintf("[%v %v reason=%v changed=%v fail=%v]",
			dig(h, "time", "time"), h["status"], h["reason"], h["changedProperties"], h["failureReason"]))
	}
	return strings.Join(parts, " ")
}

func dig(m map[string]any, ks ...string) any {
	var v any = m
	for _, k := range ks {
		mm, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = mm[k]
	}
	return v
}

func decode(raw json.RawMessage) any {
	var v any
	_ = json.Unmarshal(raw, &v)
	return v
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

func keys(m map[string]any) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "s6:", err)
	os.Exit(1)
}
