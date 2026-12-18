//go:build integration

package testkit_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/testkit"
)

// certForm returns a form with a new certificate and key, and its type.
func certForm(t *testing.T, asFiles bool, fields ...string) (string, string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "home.example"},
		DNSNames: []string{"home.example"}, NotBefore: testkit.Epoch, NotAfter: testkit.Epoch.Add(90 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string][]byte{"certificate": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		"private_key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kd})}
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	for _, name := range fields {
		if asFiles {
			w, err := form.CreateFormFile(name, name+".pem")
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write(values[name])
			continue
		}
		_ = form.WriteField(name, string(values[name]))
	}
	_ = form.Close()
	return b.String(), form.FormDataContentType()
}

// TestTLSCertificate is FR-64: the hub's own certificate, an uploaded one
// and back.
func TestTLSCertificate(t *testing.T) {
	k := testkit.Start(t)
	type info struct {
		Own     bool `json:"self_signed"`
		Subject string
	}
	var i info
	if c := k.JSON(http.MethodGet, "/api/v1/system/tls", "", &i); c != http.StatusOK || !i.Own || i.Subject != "CN=thin-ha.local" {
		t.Fatalf("getTls = %d %+v", c, i)
	}
	// Phones read the CA before anyone has logged in.
	status, ca, h := k.DoWith(http.MethodGet, "/api/v1/system/tls/ca.pem", "", testkit.Anonymous)
	if status != http.StatusOK || h.Get("Content-Type") != "application/x-x509-ca-cert" ||
		!strings.HasPrefix(string(ca), "-----BEGIN CERTIFICATE-----") || strings.Contains(string(ca), "PRIVATE") {
		t.Fatalf("ca.pem = %d %v %s", status, h, ca)
	}

	for _, asFiles := range []bool{false, true} {
		body, ct := certForm(t, asFiles, "certificate", "private_key")
		status, out, _ := k.DoWith(http.MethodPut, "/api/v1/system/tls", body, map[string]string{"Content-Type": ct})
		if status != http.StatusOK || !strings.Contains(string(out), "CN=home.example") || strings.Contains(string(out), "PRIVATE") {
			t.Fatalf("uploadTls (files %v) = %d %s", asFiles, status, out)
		}
	}
	missing, ct := certForm(t, false, "certificate")
	status, out, _ := k.DoWith(http.MethodPut, "/api/v1/system/tls", missing, map[string]string{"Content-Type": ct})
	if status != http.StatusBadRequest || !strings.Contains(string(out), "/private_key") {
		t.Errorf("without a key = %d %s", status, out)
	}
	big := strings.Replace(missing, "BEGIN", strings.Repeat("x", 70<<10), 1)
	for what, body := range map[string]string{"too big": big, "not a form": "x"} {
		if status, out, _ := k.DoWith(http.MethodPut, "/api/v1/system/tls", body, map[string]string{"Content-Type": ct}); status != http.StatusBadRequest {
			t.Errorf("%s = %d %s", what, status, out)
		}
	}
	if c := k.JSON(http.MethodDelete, "/api/v1/system/tls", "", &i); c != http.StatusOK || !i.Own {
		t.Fatalf("resetTls = %d %+v", c, i)
	}
}
