package broker

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"
)

// DefaultAddr is where Z2M connects (arch §3.3). It must stay on loopback.
const DefaultAddr = "127.0.0.1:1883"

// ErrNotLoopback is returned when the listen address is not a loopback address (NFR-06).
var ErrNotLoopback = errors.New("broker: listen address must be loopback")

// Options configure a Broker.
type Options struct {
	// Addr is the TCP listen address; DefaultAddr when empty. Port 0 picks a free port.
	Addr   string
	Logger *slog.Logger
	// Credentials, when set, are the only username and password a network
	// client may connect with (Z2M's, arch §5.3). Nil allows any local
	// client, which is what tests and the simulator use.
	Credentials *Credentials
}

// Credentials are an MQTT username and password.
type Credentials struct {
	Username string
	Password string
}

// Broker is the embedded MQTT broker with an inline client for the core.
type Broker struct {
	srv *mqtt.Server
	ln  net.Listener

	// retainMu serializes retained publishes with inline subscribes: mochi
	// scans retained messages in Subscribe without a lock that Publish takes.
	retainMu sync.Mutex
}

// Start listens on opts.Addr and starts serving. Close stops it.
func Start(ctx context.Context, opts Options) (*Broker, error) {
	addr := opts.Addr
	if addr == "" {
		addr = DefaultAddr
	}
	if err := checkLoopback(addr); err != nil {
		return nil, err
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("broker: %w", err)
	}

	srv := mqtt.New(&mqtt.Options{InlineClient: true, Logger: logger})
	var hook mqtt.Hook = new(auth.AllowHook)
	if c := opts.Credentials; c != nil {
		hook = &credentialHook{user: []byte(c.Username), pass: []byte(c.Password)}
	}
	if err := srv.AddHook(hook, nil); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("broker: %w", err)
	}
	if err := srv.AddListener(listeners.NewNet("tcp", ln)); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("broker: %w", err)
	}
	if err := srv.Serve(); err != nil {
		_ = srv.Close()
		return nil, fmt.Errorf("broker: %w", err)
	}
	return &Broker{srv: srv, ln: ln}, nil
}

// Addr is the address the broker listens on.
func (b *Broker) Addr() string { return b.ln.Addr().String() }

// Publish sends payload to topic at QoS 0.
func (b *Broker) Publish(topic string, payload []byte, retain bool) error {
	if retain {
		b.retainMu.Lock()
		defer b.retainMu.Unlock()
	}
	if err := b.srv.Publish(topic, payload, retain, 0); err != nil {
		return fmt.Errorf("broker: publish %s: %w", topic, err)
	}
	return nil
}

// Subscribe registers h for filter under id. Retained messages that match are
// delivered before Subscribe returns. The same id is needed to Unsubscribe.
// h runs on the publisher's goroutine, so it must not block, and it must not
// publish retained messages or subscribe.
func (b *Broker) Subscribe(filter string, id int, h func(topic string, payload []byte)) error {
	b.retainMu.Lock()
	defer b.retainMu.Unlock()
	err := b.srv.Subscribe(filter, id, func(_ *mqtt.Client, _ packets.Subscription, pk packets.Packet) {
		h(pk.TopicName, pk.Payload)
	})
	if err != nil {
		return fmt.Errorf("broker: subscribe %s: %w", filter, err)
	}
	return nil
}

// Unsubscribe removes the inline subscription filter/id.
func (b *Broker) Unsubscribe(filter string, id int) error {
	if err := b.srv.Unsubscribe(filter, id); err != nil {
		return fmt.Errorf("broker: unsubscribe %s: %w", filter, err)
	}
	return nil
}

// Close disconnects all clients and stops the listener.
func (b *Broker) Close() error {
	if err := b.srv.Close(); err != nil {
		return fmt.Errorf("broker: close: %w", err)
	}
	return nil
}

func checkLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("broker: %w", err)
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("%w: %q", ErrNotLoopback, addr)
	}
	return nil
}

// credentialHook lets in only clients with the configured username and
// password. The core's inline client doesn't connect, so it isn't checked.
type credentialHook struct {
	mqtt.HookBase
	user, pass []byte
}

func (h *credentialHook) ID() string { return "thinha-credentials" }

func (h *credentialHook) Provides(b byte) bool {
	return b == mqtt.OnConnectAuthenticate || b == mqtt.OnACLCheck
}

func (h *credentialHook) OnConnectAuthenticate(_ *mqtt.Client, pk packets.Packet) bool {
	userOK := subtle.ConstantTimeCompare(pk.Connect.Username, h.user) == 1
	passOK := subtle.ConstantTimeCompare(pk.Connect.Password, h.pass) == 1
	return userOK && passOK
}

func (h *credentialHook) OnACLCheck(*mqtt.Client, string, bool) bool { return true }
