// HTTPS certificates (FR-64, decision 0016): the hub's own certificate
// authority, the certificate it signs for itself, and an uploaded one.

package system

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
)

// Files of Certs. Each holds a certificate and its key, so the two can
// never get out of step.
const (
	fileCA     = "ca-with-key.pem"
	fileOwn    = "hub-with-key.pem"
	fileUpload = "uploaded-with-key.pem"
)

const (
	caLife      = 20 * 365 * 24 * time.Hour
	certLife    = 365 * 24 * time.Hour
	renewBefore = 30 * 24 * time.Hour
	// A phone's clock may be behind, and so may the Pi's on first boot.
	backdate = 24 * time.Hour
	// checkEvery is how soon a new address or a corrected clock gets a new
	// certificate. A check only reads.
	checkEvery = time.Minute
)

// HubName is the name the hub is reached at (FR-71).
const HubName = "thin-ha.local"

// CertFiles stores the certificates (store.Files).
type CertFiles interface {
	Read(name string) ([]byte, error)
	Write(name string, data []byte) error
	Remove(name string) error
}

// CertOptions configures Certs.
type CertOptions struct {
	Files  CertFiles
	Clock  clock.Clock
	Logger *slog.Logger
	// Hosts returns the names and addresses the hub is reached at; nil is
	// LocalHosts.
	Hosts func() (names []string, ips []net.IP)
}

// TLSInfo describes the certificate in use (schema TlsInfo).
type TLSInfo struct {
	Own         bool // the hub's own, not uploaded
	Subject     string
	SANs        []string
	NotAfter    time.Time
	Fingerprint string // SHA-256, hex
}

// Certs holds the HTTPS certificate in use and keeps it valid. It is safe
// for concurrent use.
type Certs struct {
	files CertFiles
	clk   clock.Clock
	log   *slog.Logger
	hosts func() ([]string, []net.IP)

	mu       sync.Mutex
	ca       *tls.Certificate
	own      *tls.Certificate
	uploaded *tls.Certificate // nil: none
	stale    bool             // the uploaded one can't be used any more
}

// NewCerts loads the certificates, making the hub's own where needed.
func NewCerts(opts CertOptions) (*Certs, error) {
	c := &Certs{files: opts.Files, clk: opts.Clock, log: opts.Logger, hosts: opts.Hosts}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	if c.hosts == nil {
		c.hosts = LocalHosts
	}
	var err error
	if c.ca, err = c.load(fileCA); err != nil {
		return nil, err
	}
	if c.ca == nil {
		if c.ca, err = c.create(fileCA, newCA(c.clk.Now()), nil); err != nil {
			return nil, err
		}
		c.log.Info("certificate authority created", "subject", c.ca.Leaf.Subject.CommonName)
	}
	if c.own, err = c.load(fileOwn); err != nil {
		return nil, err
	}
	if c.uploaded, err = c.load(fileUpload); err != nil {
		return nil, err
	}
	if err := c.check(); err != nil {
		return nil, err
	}
	return c, nil
}

// Run renews the hub's certificate when needed, until ctx ends.
func (c *Certs) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-c.clk.After(checkEvery):
		}
		if err := c.check(); err != nil {
			c.log.Error("certificate not renewed", "err", err)
		}
	}
}

// load reads a certificate and its key. A missing or damaged file is nil:
// the caller makes a new one or does without.
func (c *Certs) load(name string) (*tls.Certificate, error) {
	data, err := c.files.Read(name)
	if err != nil || data == nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(data, data)
	if err != nil {
		c.log.Error("certificate file is damaged", "file", name, "err", err)
		return nil, nil
	}
	return &cert, nil
}

// create signs tmpl with parent (nil: with its own key) and saves it.
func (c *Certs) create(name string, tmpl *x509.Certificate, parent *tls.Certificate) (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("creating %s: %w", name, err)
	}
	issuer, signer := tmpl, any(key)
	if parent != nil {
		issuer, signer = parent.Leaf, parent.PrivateKey
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, issuer, &key.PublicKey, signer)
	if err != nil {
		return nil, fmt.Errorf("creating %s: %w", name, err)
	}
	data, err := encode([][]byte{der}, key)
	if err != nil {
		return nil, fmt.Errorf("creating %s: %w", name, err)
	}
	cert, err := tls.X509KeyPair(data, data)
	if err != nil {
		return nil, fmt.Errorf("creating %s: %w", name, err)
	}
	return &cert, c.files.Write(name, data)
}

// encode returns a certificate chain and its key as one PEM file.
func encode(chain [][]byte, key crypto.PrivateKey) ([]byte, error) {
	var b bytes.Buffer
	for _, der := range chain {
		_ = pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: der}) // a Buffer never fails
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	_ = pem.Encode(&b, &pem.Block{Type: "PRIVATE KEY", Bytes: der})
	return b.Bytes(), nil
}

func serial() *big.Int {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand never fails (Go 1.24+)
	b[0] &= 0x7f
	return new(big.Int).SetBytes(b)
}

func cidr(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err) // a constant below is wrong
	}
	return n
}

// privateRanges are the addresses the CA may sign for.
var privateRanges = []*net.IPNet{cidr("10.0.0.0/8"), cidr("172.16.0.0/12"), cidr("192.168.0.0/16"), cidr("169.254.0.0/16"),
	cidr("127.0.0.0/8"), cidr("fc00::/7"), cidr("fe80::/10"), cidr("::1/128")}

// newCA is the hub's certificate authority. Its constraints make it useless
// for imitating sites on the internet, should its key be stolen.
func newCA(now time.Time) *x509.Certificate {
	n := serial()
	return &x509.Certificate{
		SerialNumber: n,
		// The suffix tells two hubs, or a reinstalled one, apart on a phone.
		Subject:   pkix.Name{CommonName: "thin-HA local CA " + hex.EncodeToString(n.Bytes()[:2])},
		NotBefore: now.Add(-backdate), NotAfter: now.Add(caLife),
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: []string{"local", "localhost"}, PermittedIPRanges: privateRanges,
	}
}

// check makes a new certificate if the hub's own needs one, and notices
// when the uploaded one has expired.
func (c *Certs) check() error {
	names, ips := c.hosts()
	now := c.clk.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if stale := c.uploaded != nil && now.After(c.uploaded.Leaf.NotAfter); stale != c.stale {
		c.stale = stale
		if stale {
			c.log.Warn("uploaded certificate expired, using the hub's own", "not_after", c.uploaded.Leaf.NotAfter)
		}
	}
	if c.own != nil && c.ownFits(now, names, ips) {
		return nil
	}
	cert, err := c.create(fileOwn, &x509.Certificate{
		SerialNumber: serial(), Subject: pkix.Name{CommonName: HubName}, DNSNames: names, IPAddresses: ips,
		NotBefore: now.Add(-backdate), NotAfter: now.Add(certLife),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true,
	}, c.ca)
	if cert != nil {
		c.own = cert // in use even if saving it failed
		c.log.Info("certificate created", "names", names, "addresses", len(ips), "not_after", cert.Leaf.NotAfter)
	}
	return err
}

// ownFits reports whether the hub's certificate is signed by its CA, has a
// while to go and covers every name and address. Extra ones don't matter,
// so losing the network doesn't make a new certificate.
func (c *Certs) ownFits(now time.Time, names []string, ips []net.IP) bool {
	leaf := c.own.Leaf
	if leaf.CheckSignatureFrom(c.ca.Leaf) != nil || now.After(leaf.NotAfter.Add(-renewBefore)) {
		return false
	}
	for _, n := range names {
		if !slices.Contains(leaf.DNSNames, n) {
			return false
		}
	}
	for _, ip := range ips {
		if !slices.ContainsFunc(leaf.IPAddresses, ip.Equal) {
			return false
		}
	}
	return true
}

// current returns the certificate in use. The caller holds c.mu.
func (c *Certs) current() *tls.Certificate {
	if c.uploaded != nil && !c.stale {
		return c.uploaded
	}
	return c.own
}

// Config is the TLS configuration of the HTTPS server. A new certificate
// is used from the next connection on.
func (c *Certs) Config() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.current(), nil
	}}
}

// CA returns the CA certificate as PEM, without its key.
func (c *Certs) CA() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.ca.Certificate[0]})
}

// Info describes the certificate in use.
func (c *Certs) Info() TLSInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	cert := c.current()
	leaf := cert.Leaf
	sum := sha256.Sum256(leaf.Raw)
	sans := append([]string{}, leaf.DNSNames...)
	for _, ip := range leaf.IPAddresses {
		sans = append(sans, ip.String())
	}
	return TLSInfo{Own: cert == c.own, Subject: leaf.Subject.String(), SANs: sans, NotAfter: leaf.NotAfter, Fingerprint: hex.EncodeToString(sum[:])}
}

// Upload uses the given PEM certificate chain and key from now on. Bad
// input is a *FieldError.
func (c *Certs) Upload(certPEM, keyPEM []byte) error {
	// X509KeyPair skips blocks it doesn't know; these two mistakes deserve
	// a better message than "failed to find any PEM data".
	if b, _ := pem.Decode(certPEM); b == nil {
		return invalid("/certificate", "format", "the certificate is not a PEM file")
	}
	b, _ := pem.Decode(keyPEM)
	if b == nil {
		return invalid("/private_key", "format", "the private key is not a PEM file")
	}
	if strings.Contains(b.Type, "ENCRYPTED") || b.Headers["DEK-Info"] != "" {
		return invalid("/private_key", "encrypted", "the private key has a password; remove it first")
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return invalid("/private_key", "mismatch", "the certificate and the private key can't be used together")
	}
	now := c.clk.Now()
	if now.After(cert.Leaf.NotAfter) {
		return invalid("/certificate", "expired", "the certificate expired on %s", cert.Leaf.NotAfter.Format(time.DateOnly))
	}
	if cert.Leaf.NotBefore.After(now.Add(backdate)) {
		return invalid("/certificate", "not_yet_valid", "the certificate is valid only from %s", cert.Leaf.NotBefore.Format(time.DateOnly))
	}
	// Written again from what was parsed, without anything else the files held.
	data, err := encode(cert.Certificate, cert.PrivateKey)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.files.Write(fileUpload, data); err != nil {
		return err
	}
	c.uploaded, c.stale = &cert, false
	return nil
}

// Reset removes the uploaded certificate and goes back to the hub's own.
func (c *Certs) Reset() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.files.Remove(fileUpload); err != nil {
		return err
	}
	c.uploaded, c.stale = nil, false
	return nil
}

var hostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// LocalHosts returns the names and private addresses of this machine.
func LocalHosts() ([]string, []net.IP) {
	names := []string{HubName, "localhost"}
	if h, err := os.Hostname(); err == nil {
		h, _, _ = strings.Cut(strings.ToLower(h), ".")
		if n := h + ".local"; hostnameRe.MatchString(h) && !slices.Contains(names, n) && h != "localhost" {
			names = append(names, n)
		}
	}
	ips := []net.IP{net.IPv4(127, 0, 0, 1).To4()}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return names, ips
	}
	for _, a := range addrs {
		// Public addresses can't be in the certificate (the CA's limits), and
		// link-local ones only work with a zone, which browsers don't take.
		if n, ok := a.(*net.IPNet); ok && n.IP.IsPrivate() {
			ips = append(ips, n.IP)
		}
	}
	return names, ips
}
