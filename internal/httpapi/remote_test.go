package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRemoteHandler(t *testing.T) {
	name := ""
	var got *http.Request
	h := Remote(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r }), func() string { return name })
	send := func(host, xff string) int {
		got = nil
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.Host = host
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := send("", ""); c != http.StatusMisdirectedRequest || got != nil {
		t.Fatalf("without a name: %d", c)
	}
	name = "home.example.ts.net"
	for _, host := range []string{"", "thin-ha.local", "127.0.0.1:8443", "home.example.ts.net.evil.example", "xhome.example.ts.net"} {
		if c := send(host, ""); c != http.StatusMisdirectedRequest || got != nil {
			t.Errorf("host %q: %d", host, c)
		}
	}
	for xff, ip := range map[string]string{"203.0.113.9": "203.0.113.9", "2001:db8::1": "2001:db8::1", "": "", "x": "", "1.2.3.4, 5.6.7.8": ""} {
		if c := send("Home.example.ts.net:443", xff); c != http.StatusOK || got == nil {
			t.Fatalf("own name: %d", c)
		}
		if c := clientOf(got); !c.Remote || c.IP != ip {
			t.Errorf("X-Forwarded-For %q: %+v", xff, c)
		}
	}
	// A header alone makes nothing remote.
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	r.Header.Set("Tailscale-Funnel-Request", "?1")
	if c := clientOf(r); c.Remote || c.IP != "192.0.2.1" || cookieNameFor(r) != cookieNameHTTP {
		t.Fatalf("client = %+v", c)
	}
}

func TestLANHandler(t *testing.T) {
	on := false
	h := LAN(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }), func() bool { return on })
	send := func(from, path string) int {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		r.RemoteAddr = from
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := send("127.0.0.1:5", "/"); c != http.StatusNoContent {
		t.Fatalf("remote access off: %d", c)
	}
	on = true
	for _, from := range []string{"127.0.0.1:5", "127.8.8.8:5", "[::1]:5", "[::ffff:127.0.0.1]:5", "nonsense"} {
		if c := send(from, "/"); c != http.StatusForbidden {
			t.Errorf("%s: %d", from, c)
		}
		if c := send(from, "/health"); c != http.StatusNoContent {
			t.Errorf("%s /health: %d", from, c)
		}
	}
	for _, from := range []string{"192.168.1.5:5", "[fe80::1%eth0]:5"} {
		if c := send(from, "/"); c != http.StatusNoContent {
			t.Errorf("%s: %d", from, c)
		}
	}
}
