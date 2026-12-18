package system

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
)

// memFiles is a CertFiles in memory.
type memFiles struct {
	m   map[string][]byte
	err error // returned by every call, if set
}

func (f *memFiles) Read(name string) ([]byte, error) { return f.m[name], f.err }

func (f *memFiles) Write(name string, data []byte) error {
	if f.err == nil {
		f.m[name] = data
	}
	return f.err
}

func (f *memFiles) Remove(name string) error {
	if f.err == nil {
		delete(f.m, name)
	}
	return f.err
}

type certRig struct {
	*Certs
	t     *testing.T
	files *memFiles
	clk   *clock.Fake
	names []string
	ips   []net.IP
}

var certStart = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func newCertRig(t *testing.T) *certRig {
	r := &certRig{t: t, files: &memFiles{m: map[string][]byte{}}, clk: clock.NewFake(certStart),
		names: []string{HubName, "localhost"}, ips: []net.IP{net.ParseIP("192.168.1.5")}}
	r.reload()
	return r
}

func (r *certRig) reload() {
	r.t.Helper()
	c, err := NewCerts(CertOptions{Files: r.files, Clock: r.clk, Hosts: func() ([]string, []net.IP) { return r.names, r.ips }})
	if err != nil {
		r.t.Fatal(err)
	}
	r.Certs = c
}

// trust checks the served certificate as a phone that trusts ca would.
func (r *certRig) trust(ca []byte, host string) error {
	r.t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		r.t.Fatal("CA() is not a certificate")
	}
	cert, err := r.Config().GetCertificate(nil)
	if err != nil {
		r.t.Fatal(err)
	}
	_, err = cert.Leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: host, CurrentTime: r.clk.Now()})
	return err
}

func TestOwnCertificateIsTrusted(t *testing.T) {
	r := newCertRig(t)
	ca := r.CA()
	if strings.Contains(string(ca), "PRIVATE") {
		t.Fatal("the CA's key is in the download")
	}
	for _, host := range []string{HubName, "localhost", "192.168.1.5"} {
		if err := r.trust(ca, host); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
	if err := r.trust(ca, "example.com"); err == nil {
		t.Error("trusted for example.com")
	}
	i := r.Info()
	if !i.Own || len(i.Fingerprint) != 64 || !slices.Equal(i.SANs, []string{HubName, "localhost", "192.168.1.5"}) || !i.NotAfter.Equal(certStart.Add(certLife)) {
		t.Errorf("Info = %+v", i)
	}
	// A restart keeps both.
	r.reload()
	if r.Info().Fingerprint != i.Fingerprint || string(r.CA()) != string(ca) {
		t.Error("a restart made new certificates")
	}
}

// TestCAOnlySignsForTheLAN: a stolen CA key can't imitate public sites.
func TestCAOnlySignsForTheLAN(t *testing.T) {
	r := newCertRig(t)
	for _, host := range []string{"example.com", "thin-ha.local.example.com", "8.8.8.8"} {
		r.names, r.ips = []string{HubName}, nil
		if ip := net.ParseIP(host); ip != nil {
			r.ips = []net.IP{ip}
		} else {
			r.names = append(r.names, host)
		}
		if err := r.check(); err != nil {
			t.Fatal(err)
		}
		if err := r.trust(r.CA(), host); err == nil {
			t.Errorf("a certificate for %s is trusted", host)
		}
	}
}

func TestRenewal(t *testing.T) {
	r := newCertRig(t)
	ca := r.CA()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	// renewed moves the time by d and waits for the next certificate.
	renewed := func(what string, d time.Duration) {
		t.Helper()
		before := r.Info().Fingerprint
		r.clk.Advance(d)
		for deadline := time.Now().Add(5 * time.Second); r.Info().Fingerprint == before; {
			if time.Now().After(deadline) {
				t.Fatalf("%s: no new certificate", what)
			}
			r.clk.Advance(checkEvery)
			time.Sleep(time.Millisecond)
		}
		if err := r.trust(ca, HubName); err != nil {
			t.Fatalf("%s: phones must trust it again: %v", what, err)
		}
	}
	renewed("30 days before the end", certLife-renewBefore+time.Minute)
	if got := r.Info().NotAfter; got.Before(r.clk.Now().Add(certLife - time.Hour)) {
		t.Errorf("NotAfter = %v", got)
	}
}

func TestNewAddressOrName(t *testing.T) {
	r := newCertRig(t)
	ca := r.CA()
	first := r.Info().Fingerprint
	check := func() string {
		t.Helper()
		if err := r.check(); err != nil {
			t.Fatal(err)
		}
		return r.Info().Fingerprint
	}
	all := r.ips
	r.ips = nil
	if check() != first {
		t.Error("losing the network made a new certificate")
	}
	r.ips = append(all, net.ParseIP("10.0.0.7"))
	second := check()
	if second == first || r.trust(ca, "10.0.0.7") != nil {
		t.Error("the new address isn't covered")
	}
	r.names = append(r.names, "attic.local")
	if check() == second || r.trust(ca, "attic.local") != nil {
		t.Error("the new name isn't covered")
	}
}

func TestDamagedFiles(t *testing.T) {
	r := newCertRig(t)
	ca := string(r.CA())
	r.files.m[fileOwn] = []byte("junk")
	r.files.m[fileUpload] = []byte("junk")
	r.reload()
	if err := r.trust([]byte(ca), HubName); err != nil || !r.Info().Own {
		t.Fatalf("not repaired: %v", err)
	}
	// A new CA can't vouch for the old certificate, so that is replaced too.
	delete(r.files.m, fileCA)
	r.reload()
	if string(r.CA()) == ca || r.trust(r.CA(), HubName) != nil {
		t.Fatal("the certificate doesn't match the new CA")
	}
	r.files.err = errors.New("disk")
	if _, err := NewCerts(CertOptions{Files: r.files, Clock: r.clk}); err == nil {
		t.Fatal("want the read error")
	}
	if err := r.Reset(); err == nil {
		t.Fatal("want the remove error")
	}
	if cert, key := pair(t, certStart, certStart.Add(time.Hour)); r.Upload(cert, key) == nil {
		t.Fatal("want the write error")
	}
	r.ips = append(r.ips, net.ParseIP("10.0.0.8"))
	if err := r.check(); err == nil || r.trust(r.CA(), "10.0.0.8") != nil {
		t.Fatalf("an unsaved certificate must still be used (err %v)", err)
	}
}

// pair makes a self-signed certificate as a user would upload.
func pair(t *testing.T, from, to time.Time) (cert, key []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "home.example"},
		DNSNames: []string{"home.example"}, NotBefore: from, NotAfter: to}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd})
}

func TestUpload(t *testing.T) {
	r := newCertRig(t)
	own := r.Info().Fingerprint
	cert, key := pair(t, certStart, certStart.Add(48*time.Hour))
	_, otherKey := pair(t, certStart, certStart.Add(48*time.Hour))
	expired, expiredKey := pair(t, certStart.Add(-48*time.Hour), certStart.Add(-time.Hour))
	future, futureKey := pair(t, certStart.Add(72*time.Hour), certStart.Add(96*time.Hour))
	locked := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte("x")})
	for name, tt := range map[string]struct {
		cert, key  []byte
		path, code string
	}{
		"not PEM":       {[]byte("x"), key, "/certificate", "format"},
		"key not PEM":   {cert, []byte("x"), "/private_key", "format"},
		"other key":     {cert, otherKey, "/private_key", "mismatch"},
		"swapped":       {key, cert, "/private_key", "mismatch"},
		"locked key":    {cert, locked, "/private_key", "encrypted"},
		"expired":       {expired, expiredKey, "/certificate", "expired"},
		"not valid yet": {future, futureKey, "/certificate", "not_yet_valid"},
	} {
		var fe *FieldError
		if err := r.Upload(tt.cert, tt.key); !errors.As(err, &fe) || fe.Path != tt.path || fe.Code != tt.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	if r.Info().Fingerprint != own {
		t.Fatal("a refused upload changed the certificate")
	}

	// The certificate file may hold the key too; only one of each is kept.
	if err := r.Upload(append(append([]byte{}, otherKey...), cert...), key); err != nil {
		t.Fatal(err)
	}
	r.reload()
	i := r.Info()
	if i.Own || i.Subject != "CN=home.example" || i.Fingerprint == own {
		t.Fatalf("after the upload: %+v", i)
	}
	r.clk.Advance(49 * time.Hour)
	if err := r.check(); err != nil || !r.Info().Own {
		t.Fatalf("an expired upload is still used (err %v)", err)
	}
	if err := r.Upload(pair(t, certStart, certStart.Add(99*time.Hour))); err != nil || r.Info().Own {
		t.Fatalf("a new upload isn't used (err %v)", err)
	}
	if err := r.Reset(); err != nil || r.Info().Fingerprint != own || r.files.m[fileUpload] != nil {
		t.Fatalf("Reset: %v %+v", err, r.Info())
	}
}

func TestLocalHosts(t *testing.T) {
	names, ips := LocalHosts()
	if !slices.Contains(names, HubName) || !slices.Contains(names, "localhost") || len(ips) == 0 {
		t.Fatalf("LocalHosts = %v %v", names, ips)
	}
	// The real ones must pass the CA's limits.
	c, err := NewCerts(CertOptions{Files: &memFiles{m: map[string][]byte{}}, Clock: clock.Real{}})
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(c.CA())
	if _, err := c.own.Leaf.Verify(x509.VerifyOptions{Roots: pool}); err != nil {
		t.Fatal(err)
	}
	if c.Config().MinVersion != tls.VersionTLS12 {
		t.Error("old TLS versions allowed")
	}
}
