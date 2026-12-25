package httpapi

import (
	"io"
	"net"
	"net/http"

	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/system"
)

func (s *Server) addTLS() {
	for _, r := range []struct {
		method, path string
		role         Role
		h            http.HandlerFunc
	}{
		{http.MethodGet, "/system/tls", RoleAdmin, s.getTLS},
		{http.MethodPut, "/system/tls", RoleAdmin, s.uploadTLS},
		{http.MethodDelete, "/system/tls", RoleAdmin, s.resetTLS},
		{http.MethodGet, "/system/tls/ca.pem", RolePublic, s.getTLSCA},
	} {
		s.add(Route{Method: r.method, Path: API + r.path, Role: r.role, API: true, LANOnly: r.role == RolePublic, Handler: r.h})
	}
}

func writeTLS(w http.ResponseWriter, i system.TLSInfo, err error) {
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"self_signed": i.Own, "subject": i.Subject, "sans": i.SANs,
		"not_after": ts(i.NotAfter), "fingerprint_sha256": i.Fingerprint})
}

func (s *Server) getTLS(w http.ResponseWriter, r *http.Request) {
	i, err := s.opts.Service.TLS(r.Context())
	writeTLS(w, i, err)
}

func (s *Server) uploadTLS(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	// The whole body fits in memory, so the key is never written to a
	// temporary file.
	if err := r.ParseMultipartForm(maxBody); err != nil { // #nosec G120 -- the body is limited above
		writeError(w, bodyError("/certificate", "the body must be a form with certificate and private_key, 64 KB at most"))
		return
	}
	cert, key := formPart(r, "certificate"), formPart(r, "private_key")
	for name, v := range map[string][]byte{"certificate": cert, "private_key": key} {
		if len(v) == 0 {
			writeError(w, &service.Error{Code: service.CodeValidation, Detail: name + " is missing",
				Fields: []service.FieldError{{Path: "/" + name, Code: "required", Message: name + " is required"}}})
			return
		}
	}
	i, err := s.opts.Service.UploadTLS(r.Context(), cert, key)
	writeTLS(w, i, err)
}

// formPart returns a form field sent as text or as a file.
func formPart(r *http.Request, name string) []byte {
	if v := r.FormValue(name); v != "" {
		return []byte(v)
	}
	f, _, err := r.FormFile(name)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil
	}
	return b
}

func (s *Server) resetTLS(w http.ResponseWriter, r *http.Request) {
	i, err := s.opts.Service.ResetTLS(r.Context())
	writeTLS(w, i, err)
}

// getTLSCA serves the CA certificate in the form phones offer to install.
func (s *Server) getTLSCA(w http.ResponseWriter, _ *http.Request) {
	ca, err := s.opts.Service.CACertificate()
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `inline; filename="thin-ha-ca.crt"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(ca)
}

// PlainHTTP is the handler of the HTTP listener next to an HTTPS one: it
// redirects to httpsPort, or serves api while allowed (the setting
// network.http_enabled) says so. /health always answers, for the checks of
// the updater and scripts.
func PlainHTTP(api http.Handler, httpsPort string, allowed func() bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" || allowed() {
			api.ServeHTTP(w, r)
			return
		}
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if httpsPort != "443" {
			host = net.JoinHostPort(trimBrackets(host), httpsPort)
		}
		// Not cached: the setting may change.
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect) // #nosec G710 -- the same host, which a link can't set
	})
}

func trimBrackets(host string) string {
	if len(host) > 1 && host[0] == '[' && host[len(host)-1] == ']' {
		return host[1 : len(host)-1]
	}
	return host
}
