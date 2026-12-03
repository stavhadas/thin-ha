// Package testkit starts a whole core in-process for integration tests
// (testing.md §4): the embedded broker on a random port, the Zigbee2MQTT
// simulator, the HTTP API on an httptest server and a fake clock.
//
// M0 wires the broker, simulator and /health. PairDevice and WaitState arrive
// with the adapter and state engine in M1; ValidateResponse (CT-4) arrives
// with the first /api/v1 operation.
package testkit

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/broker"
	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/httpapi"
	"github.com/stavhadas/thin-ha/sim"
)

// Epoch is where the kit's fake clock starts.
var Epoch = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// Scenario is the built-in scenario Start simulates.
const Scenario = "scenarios/one-light.json"

// Message is one MQTT message seen by Messages.
type Message struct {
	Topic   string
	Payload []byte
}

// Kit is one running core. All of it is stopped by t.Cleanup.
type Kit struct {
	t      testing.TB
	URL    string
	Clock  *clock.Fake
	Broker *broker.Broker
	Sim    *sim.Sim

	subID atomic.Int64
}

// Start starts a core with the built-in one-light scenario.
func Start(t testing.TB) *Kit {
	t.Helper()
	k := &Kit{t: t, Clock: clock.NewFake(Epoch)}

	b, err := broker.Start(context.Background(), broker.Options{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	k.Broker = b
	t.Cleanup(func() {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
	})

	sc, err := sim.Load(sim.Builtin, Scenario)
	if err != nil {
		t.Fatal(err)
	}
	k.Sim = sim.New(b, k.Clock, sc, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- k.Sim.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	api := httpapi.New(httpapi.Options{Clock: k.Clock, Started: k.Clock.Now()})
	srv := httptest.NewServer(api)
	k.URL = srv.URL
	t.Cleanup(srv.Close)
	return k
}

// Get requests path from the core and returns the status code and body.
func (k *Kit) Get(path string) (int, []byte) {
	k.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, k.URL+path, nil)
	if err != nil {
		k.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		k.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		k.t.Fatal(err)
	}
	return resp.StatusCode, body
}

// Messages subscribes to filter until the test ends. Retained messages come first.
func (k *Kit) Messages(filter string) <-chan Message {
	k.t.Helper()
	ch := make(chan Message, 256)
	id := int(k.subID.Add(1))
	err := k.Broker.Subscribe(filter, id, func(topic string, payload []byte) {
		select {
		case ch <- Message{Topic: topic, Payload: append([]byte(nil), payload...)}:
		default:
			k.t.Errorf("testkit: message buffer for %q is full", filter)
		}
	})
	if err != nil {
		k.t.Fatal(err)
	}
	k.t.Cleanup(func() { _ = k.Broker.Unsubscribe(filter, id) })
	return ch
}

// Next returns the next message from ch, failing the test after timeout.
func (k *Kit) Next(ch <-chan Message, timeout time.Duration) Message {
	k.t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case m := <-ch:
		return m
	case <-timer.C:
		k.t.Fatalf("testkit: no message within %s", timeout)
		return Message{}
	}
}

// WaitTopic returns the first message on topic (a retained one if present).
func (k *Kit) WaitTopic(topic string, timeout time.Duration) []byte {
	k.t.Helper()
	return k.Next(k.Messages(topic), timeout).Payload
}

// Publish sends a message as an MQTT client would.
func (k *Kit) Publish(topic, payload string) {
	k.t.Helper()
	if err := k.Broker.Publish(topic, []byte(payload), false); err != nil {
		k.t.Fatal(err)
	}
}
