package httpapi

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/stavhadas/thin-ha/internal/service"
)

// remoteKey marks a request that came in on the remote listener.
type remoteKey struct{}

// remoteFrom is what is known about a remote client.
type remoteFrom struct{ ip string }

func remoteOf(r *http.Request) (remoteFrom, bool) {
	from, ok := r.Context().Value(remoteKey{}).(remoteFrom)
	return from, ok
}

// isRemote reports whether a request came in through remote access. Only the
// listener decides that, never a header (decision 0015).
func isRemote(r *http.Request) bool {
	_, ok := remoteOf(r)
	return ok
}

// Remote is the handler of the remote listener, which only tailscaled
// connects to: api with the remote policy (FR-67). host returns the hub's
// public name, "" while it has none; requests for another one are refused.
func Remote(api http.Handler, host func() string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.Host
		if h, _, err := net.SplitHostPort(name); err == nil {
			name = h
		}
		if want := host(); want == "" || !strings.EqualFold(name, want) {
			w.WriteHeader(http.StatusMisdirectedRequest)
			return
		}
		// tailscaled replaces the header with the address it sees (spike S-7).
		var from remoteFrom
		if ip, err := netip.ParseAddr(r.Header.Get("X-Forwarded-For")); err == nil {
			from.ip = ip.String()
		}
		api.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), remoteKey{}, from)))
	})
}

// LAN is the handler of the listeners on the LAN. While remote access is on,
// tailscaled passes connections of tailnet devices to any port on to
// 127.0.0.1, where they would get around the remote policy. So loopback
// clients then get /health only (decision 0017).
func LAN(api http.Handler, remoteOn func() bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" && remoteOn() && fromLoopback(r) {
			writeError(w, &service.Error{Code: service.CodeForbidden,
				Detail: "while remote access is on, use the hub's address on the LAN instead of localhost"})
			return
		}
		api.ServeHTTP(w, r)
	})
}

// fromLoopback also says yes if the address can't be read.
func fromLoopback(r *http.Request) bool {
	a, err := netip.ParseAddrPort(r.RemoteAddr)
	return err != nil || a.Addr().Unmap().IsLoopback()
}
