package broker

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func start(t *testing.T) *Broker {
	t.Helper()
	b, err := Start(t.Context(), Options{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
	})
	return b
}

func TestPublishSubscribe(t *testing.T) {
	b := start(t)

	if err := b.Publish("z/bridge/state", []byte(`{"state":"online"}`), true); err != nil {
		t.Fatal(err)
	}

	got := make(chan string, 4)
	if err := b.Subscribe("z/#", 1, func(topic string, payload []byte) { got <- topic + " " + string(payload) }); err != nil {
		t.Fatal(err)
	}
	// The retained message arrives during Subscribe.
	if g := <-got; g != `z/bridge/state {"state":"online"}` {
		t.Fatalf("retained: got %q", g)
	}

	if err := b.Publish("z/lamp", []byte("on"), false); err != nil {
		t.Fatal(err)
	}
	if g := <-got; g != "z/lamp on" {
		t.Fatalf("live: got %q", g)
	}

	if err := b.Unsubscribe("z/#", 1); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish("z/lamp", []byte("off"), false); err != nil {
		t.Fatal(err)
	}
	select {
	case g := <-got:
		t.Fatalf("after unsubscribe: got %q", g)
	default:
	}
}

func TestBadFilter(t *testing.T) {
	b := start(t)
	if err := b.Subscribe("a/#/b", 1, func(string, []byte) {}); err == nil {
		t.Fatal("want an error for an invalid filter")
	}
	if err := b.Publish("a/+", nil, false); err == nil {
		t.Fatal("want an error for a wildcard topic")
	}
}

func TestTCPClientCanConnect(t *testing.T) {
	b := start(t)
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", b.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	// MQTT 3.1.1 CONNECT, clean session, client id "t", keepalive 60 s.
	connect := []byte{0x10, 13, 0, 4, 'M', 'Q', 'T', 'T', 4, 0x02, 0, 60, 0, 1, 't'}
	if _, err := conn.Write(connect); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	ack := make([]byte, 4)
	if _, err := bufio.NewReader(conn).Read(ack); err != nil {
		t.Fatal(err)
	}
	if ack[0] != 0x20 || ack[3] != 0 {
		t.Fatalf("want CONNACK accepted, got % x", ack)
	}
}

func TestLoopbackOnly(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:0", ":0", "192.168.1.2:1883", "example.com:1883"} {
		if _, err := Start(t.Context(), Options{Addr: addr}); !errors.Is(err, ErrNotLoopback) {
			t.Errorf("%s: want ErrNotLoopback, got %v", addr, err)
		}
	}
	if _, err := Start(t.Context(), Options{Addr: "nonsense"}); err == nil {
		t.Error("want an error for a malformed address")
	}
	for _, addr := range []string{"localhost:0", "[::1]:0"} {
		b, err := Start(t.Context(), Options{Addr: addr})
		if err != nil {
			t.Logf("%s: %v (no IPv6 loopback here?)", addr, err)
			continue
		}
		_ = b.Close()
	}
}

func TestPortInUse(t *testing.T) {
	b := start(t)
	if _, err := Start(t.Context(), Options{Addr: b.Addr()}); err == nil {
		t.Fatal("want an error when the port is taken")
	}
}

// connack connects over TCP with optional credentials and returns the
// CONNACK return code (0 = accepted).
func connack(t *testing.T, addr, user, pass string) byte {
	t.Helper()
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	str := func(s string) []byte { return append(binary.BigEndian.AppendUint16(nil, uint16(len(s))), s...) } //nolint:gosec // short test strings
	flags := byte(0x02)
	payload := str("t")
	if user != "" {
		flags |= 0x80 | 0x40
		payload = append(append(payload, str(user)...), str(pass)...)
	}
	body := append(append(str("MQTT"), 4, flags, 0, 60), payload...)
	if _, err := conn.Write(append([]byte{0x10, byte(len(body))}, body...)); err != nil { //nolint:gosec // < 128 bytes
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	ack := make([]byte, 4)
	if _, err := io.ReadFull(conn, ack); err != nil {
		t.Fatal(err)
	}
	return ack[3]
}

func TestCredentials(t *testing.T) {
	b, err := Start(t.Context(), Options{Addr: "127.0.0.1:0", Credentials: &Credentials{Username: "z2m", Password: "s3cret"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	if code := connack(t, b.Addr(), "z2m", "s3cret"); code != 0 {
		t.Fatalf("right credentials: code %d", code)
	}
	for _, c := range [][2]string{{"z2m", "wrong"}, {"other", "s3cret"}, {"", ""}} {
		if code := connack(t, b.Addr(), c[0], c[1]); code == 0 {
			t.Fatalf("%v accepted", c)
		}
	}
	// The inline client is not affected.
	got := make(chan string, 1)
	if err := b.Subscribe("x", 1, func(_ string, p []byte) { got <- string(p) }); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish("x", []byte("hi"), false); err != nil {
		t.Fatal(err)
	}
	if g := <-got; g != "hi" {
		t.Fatalf("inline = %q", g)
	}
}
