package mqtt

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
	mochi "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	mpackets "github.com/mochi-mqtt/server/v2/packets"

	"runsten/internal/core"
	"runsten/internal/platform/clock"
	"runsten/internal/publish"
	"runsten/internal/simulator/mqttlistener"
)

const (
	account = "5f0c9c1e-8a2b-4d3c-b1e0-7a6f5e4d3c2b"
	vehicle = "0b7e6a52-3f1d-4c8e-9a51-1f2d3c4b5a69"
	second  = "1c8f7b63-4a2e-4d9f-8b62-2a3e4d5c6b7a"
	state   = "runsten/vehicles/" + vehicle + "/"
)

var (
	quiet = slog.New(slog.NewTextHandler(io.Discard, nil))
	t0    = time.Date(2026, 10, 4, 8, 0, 0, 0, time.UTC)
)

// testBroker is an embedded broker that records the messages it receives.
type testBroker struct {
	*mochi.Server
	addr string

	mu       sync.Mutex
	received []string // topic=payload, in order
}

// startBroker starts a broker on the loopback, over TLS with cfg, and with the users of
// ledger (nil: anyone).
func startBroker(t *testing.T, cfg *tls.Config, ledger *auth.Ledger) *testBroker {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if cfg != nil {
		ln = tls.NewListener(ln, cfg)
	}
	srv := mochi.New(&mochi.Options{InlineClient: true, Logger: quiet})
	if ledger == nil {
		err = srv.AddHook(new(auth.AllowHook), nil)
	} else {
		err = srv.AddHook(new(auth.Hook), &auth.Options{Ledger: ledger})
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.AddHook(&inOrder{srv: srv, open: map[*mochi.Client]*session{}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := srv.AddListener(mqttlistener.New("test", ln)); err != nil {
		t.Fatal(err)
	}
	if err := srv.Serve(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	b := &testBroker{Server: srv, addr: addr}
	if err := srv.Subscribe("runsten/#", 1, func(_ *mochi.Client, _ mpackets.Subscription, pk mpackets.Packet) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.received = append(b.received, pk.TopicName+"="+string(pk.Payload))
	}); err != nil {
		t.Fatal(err)
	}
	return b
}

// inOrder has a session that takes over a client identifier wait until the broker is
// done with the one it takes over, in the order the publisher's connections came. A
// configuration changed closes its connection, its DISCONNECT sent, before the next one
// opens under the same identifier: on a network, the broker reads that DISCONNECT first.
// The embedded broker reads each connection in its own goroutine, on the loopback: the
// next CONNECT may take the session over before the DISCONNECT is read, and mochi then
// cuts the session and publishes its testament, the availability offline, retained over
// what the closed connection had emptied or the next one published.
type inOrder struct {
	mochi.HookBase
	srv  *mochi.Server
	mu   sync.Mutex
	open map[*mochi.Client]*session // the sessions established, until each ends and is dropped
}

// session is closed once the broker is done reading it; drops tells whether mochi then
// removes its identifier from its clients, after OnDisconnect.
type session struct {
	ended chan struct{}
	drops bool
}

func (*inOrder) ID() string { return "in-order" }

func (*inOrder) Provides(b byte) bool {
	return slices.Contains([]byte{mochi.OnSessionEstablish, mochi.OnDisconnect}, b)
}

// OnSessionEstablish waits, a few seconds at most, for the end of a session of the same
// identifier still open, then for mochi to drop that session's entry: mochi removes it by
// identifier once OnDisconnect returns, and would remove this one's if it were added
// first. Past the deadline, the session is taken over, as mochi does. The session is
// registered here, before its CONNACK, so that a client quick to close and come back finds
// it. One whose CONNACK fails is never told ended: the next waits for the deadline. An
// ended session that mochi dropped is forgotten here, once nothing can wait on it.
func (h *inOrder) OnSessionEstablish(cl *mochi.Client, _ mpackets.Packet) {
	h.mu.Lock()
	var others []*session
	var clients []*mochi.Client
	for other, s := range h.open {
		if other.ID == cl.ID {
			others, clients = append(others, s), append(clients, other)
		}
	}
	h.mu.Unlock()
	deadline := time.After(5 * time.Second)
wait:
	for i, s := range others {
		select {
		case <-s.ended:
		case <-deadline:
			break wait
		}
		for s.drops {
			if cur, ok := h.srv.Clients.Get(cl.ID); !ok || cur != clients[i] {
				break
			}
			select {
			case <-time.After(time.Millisecond):
			case <-deadline:
				break wait
			}
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, other := range clients {
		if h.dropped(other) {
			delete(h.open, other)
		}
	}
	h.open[cl] = &session{ended: make(chan struct{})}
}

// dropped tells whether a session ended and mochi no longer holds its entry, under h.mu.
func (h *inOrder) dropped(cl *mochi.Client) bool {
	s, ok := h.open[cl]
	if !ok {
		return true
	}
	select {
	case <-s.ended:
	default:
		return false
	}
	cur, ok := h.srv.Clients.Get(cl.ID)
	return !ok || cur != cl
}

// OnDisconnect is called once the broker sent the session's testament, if it does, and
// before it drops the session's entry, when expire says it will. A session mochi drops
// stays known until it has: a session of the same identifier that comes in between, before
// mochi drops it, must find it and wait, or mochi would drop that one's entry instead.
func (h *inOrder) OnDisconnect(cl *mochi.Client, _ error, expire bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.open[cl]; ok {
		s.drops = expire
		close(s.ended)
		if !expire {
			delete(h.open, cl)
		}
	}
}

// retained returns the messages the broker keeps under runsten/: an empty one removed
// its topic's.
func (b *testBroker) retained() map[string]string { return b.retainedUnder("runsten/#") }

// retainedUnder returns the messages the broker keeps under filter.
func (b *testBroker) retainedUnder(filter string) map[string]string {
	m := map[string]string{}
	for _, pk := range b.Topics.Messages(filter) {
		m[pk.TopicName] = string(pk.Payload)
	}
	return m
}

// take returns the messages received since the previous take.
func (b *testBroker) take() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	got := b.received
	b.received = nil
	return got
}

// takeAtLeast waits for n messages since the previous take, and returns them all: the
// broker acknowledges a message before its subscribers get it, so a publication done is
// not yet a message received.
func (b *testBroker) takeAtLeast(t *testing.T, n int) []string {
	t.Helper()
	var got []string
	eventually(t, fmt.Sprintf("%d messages", n), func() bool {
		got = append(got, b.take()...)
		return len(got) >= n
	})
	return got
}

// takeAll waits for each of want since the previous take, whatever else comes between:
// a message published earlier may still be on its way, so counting messages would not
// tell that those expected are in.
func (b *testBroker) takeAll(t *testing.T, want ...string) {
	t.Helper()
	var got []string
	eventually(t, fmt.Sprintf("%v", want), func() bool {
		got = append(got, b.take()...)
		return !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(got, w) })
	})
}

// memStore holds the accounts' brokers and the statuses written.
type memStore struct {
	mu       sync.Mutex
	brokers  map[string]publish.Broker
	status   map[string]publish.Status
	readErr  error
	reads    int
	writeErr error
	// creds are the credentials of the vehicles read with one, by ID.
	creds    map[string]publish.Credential
	credsErr error
}

func newStore(brokers ...publish.Broker) *memStore {
	s := &memStore{brokers: map[string]publish.Broker{}, status: map[string]publish.Status{}}
	for _, b := range brokers {
		s.brokers[b.AccountID] = b
	}
	return s
}

func (s *memStore) MQTTBrokers(context.Context) ([]publish.BrokerRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var refs []publish.BrokerRef
	for _, b := range s.brokers {
		refs = append(refs, publish.BrokerRef{AccountID: b.AccountID, UpdatedAt: b.UpdatedAt})
	}
	return refs, nil
}

func (s *memStore) PublishBroker(_ context.Context, accountID string) (publish.Broker, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	if s.readErr != nil {
		return publish.Broker{}, false, s.readErr
	}
	b, ok := s.brokers[accountID]
	return b, ok, nil
}

// SaveMQTTStatus keeps the stored times a zero one leaves, as the store does.
func (s *memStore) SaveMQTTStatus(_ context.Context, accountID string, updatedAt time.Time, st publish.Status) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writeErr != nil {
		return s.writeErr
	}
	if b, ok := s.brokers[accountID]; !ok || !b.UpdatedAt.Equal(updatedAt) {
		return nil
	}
	old := s.status[accountID]
	if st.ConnectedAt.IsZero() {
		st.ConnectedAt = old.ConnectedAt
	}
	if st.FailedAt.IsZero() {
		st.FailedAt, st.Failure = old.FailedAt, old.Failure
	}
	s.status[accountID] = st
	return nil
}

func (s *memStore) PublishCredentials(context.Context, string) (map[string]publish.Credential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	creds := make(map[string]publish.Credential, len(s.creds))
	for id, c := range s.creds {
		creds[id] = c
	}
	return creds, s.credsErr
}

// setCredential sets the credential vehicle is read with.
func (s *memStore) setCredential(c publish.Credential) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.creds == nil {
		s.creds = map[string]publish.Credential{}
	}
	s.creds[vehicle] = c
}

func (s *memStore) statusOf() publish.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status[account]
}

func (s *memStore) set(b publish.Broker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.brokers[b.AccountID] = b
	delete(s.status, b.AccountID)
}

// states gives each vehicle's current state and health.
type states struct {
	current   map[string]core.Current
	health    map[string]core.CurrentHealth
	openSince map[string]time.Time
	err       error
	healthErr error
	openErr   error
}

func (s *states) Current(_ context.Context, _, vehicleID string, _ time.Time) (core.Current, error) {
	return s.current[vehicleID], s.err
}

func (s *states) OpenSince(_ context.Context, _, vehicleID string, _ time.Time) (time.Time, error) {
	return s.openSince[vehicleID], s.openErr
}

func (s *states) Health(_ context.Context, _, vehicleID string, _ time.Time) (core.CurrentHealth, error) {
	return s.health[vehicleID], s.healthErr
}

// models gives each vehicle's model; unknown by default.
type models map[string]publish.Model

func (m models) Model(_ context.Context, _, vehicleID string, _ core.Current) (publish.Model, error) {
	return m[vehicleID], nil
}

func currentWith(soc float64) core.Current {
	return core.Latest([]core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: core.Snapshot{
		Covers: core.FieldSoC | core.FieldEngine | core.FieldPosition,
		SoC:    core.Some(soc, t0), Engine: core.Some(core.EngineStopped, t0),
		Position: core.Some(core.Position{Lat: 59.3293, Lon: 18.0686}, t0),
	}}})
}

func brokerAt(url string) publish.Broker {
	return publish.Broker{
		AccountID: account, URL: url, TopicPrefix: "runsten", Discovery: true, DiscoveryPrefix: "homeassistant",
		PublishLocation: true, UpdatedAt: t0,
	}
}

// eventually calls f until it holds, for a few seconds: paho connects in its goroutines.
func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for !f() {
		select {
		case <-deadline:
			t.Fatalf("%s: not after 10 s", what)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// inAccount are the account's vehicles, unless a test removes one.
var inAccount = map[string][]string{account: {vehicle, second}}

// synced runs a Sync with the account's vehicles, which must not fail.
func synced(t *testing.T, p *Publisher, withheld map[string]bool) {
	t.Helper()
	syncedWith(t, p, inAccount, withheld)
}

func syncedWith(t *testing.T, p *Publisher, vehicles map[string][]string, withheld map[string]bool) {
	t.Helper()
	if err := p.Sync(context.Background(), vehicles, withheld); err != nil {
		t.Fatal(err)
	}
}

// connected syncs p until its connection to account's broker is told connected.
func connected(t *testing.T, p *Publisher, st *memStore) {
	t.Helper()
	connectedWith(t, p, st, inAccount)
}

func connectedWith(t *testing.T, p *Publisher, st *memStore, vehicles map[string][]string) {
	t.Helper()
	eventually(t, "connected", func() bool {
		syncedWith(t, p, vehicles, nil)
		s := st.statusOf()
		return !s.ConnectedAt.IsZero() && !s.FailedAt.After(s.ConnectedAt)
	})
}

// Paho can report an open connection before its notification goroutine runs.
// Flush on both sides of that notification, then change the battery level to
// mark the end of the batch at the broker.
func TestPublishBeforeConnectedNotification(t *testing.T) {
	b := startBroker(t, nil, nil)
	p := New(nil, nil, nil, clock.NewManual(t0), false, quiet)
	c := &conn{
		b:      brokerAt("mqtt://" + b.addr),
		models: map[string]publish.Model{vehicle: {}},
		values: map[string][]publish.Message{vehicle: {{Topic: state + "battery_level", Payload: "80", Retained: true}}},
		sent:   map[string]map[string]string{},
	}
	opts := p.options(c)
	notify := opts.OnConnectionNotification
	opts.OnConnectionNotification = nil
	c.client = paho.NewClient(opts)
	defer c.client.Disconnect(quiesce)
	if tok := c.client.Connect(); !tok.WaitTimeout(connectTimeout) || tok.Error() != nil {
		t.Fatalf("connect: %v", tok.Error())
	}
	flush := func() {
		t.Helper()
		if err := p.flush(c); err != nil {
			t.Fatal(err)
		}
	}
	flush()
	notify(c.client, paho.ConnectionNotificationConnected{})
	flush()
	c.values[vehicle][0].Payload = "81"
	flush()
	want := []string{"runsten/status=online", state + "battery_level=80", state + "battery_level=81"}
	if got := b.takeAtLeast(t, len(want)); !slices.Equal(got, want) {
		t.Fatalf("received %v, want %v", got, want)
	}
}

// TestPublish: connected, the publisher says it is online, with its testament, then the
// vehicle's state, retained, an unknown value removed; then only what changes; a
// connection lost and opened again gets everything again; closed, it says offline.
func TestPublish(t *testing.T) {
	b := startBroker(t, nil, nil)
	st := newStore(brokerAt("mqtt://" + b.addr))
	sts := &states{current: map[string]core.Current{vehicle: currentWith(80)}}
	p := New(st, sts, models{}, clock.NewManual(t0), false, quiet)
	defer p.Close()

	// Nothing sent before the connection: the state waits for it.
	if err := p.Publish(context.Background(), account, vehicle); err != nil {
		t.Fatal(err)
	}
	connectedWith(t, p, st, map[string][]string{account: {vehicle}})
	if err := p.Publish(context.Background(), account, vehicle); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"runsten/status": "online", state + "battery_level": "80", state + "engine": "stopped",
		state + "location": `{"latitude":59.3293,"longitude":18.0686}`, state + "read_at": "2026-10-04T08:00:00Z",
	}
	eventually(t, "state retained", func() bool { return equal(b.retained(), want) })
	cl, ok := b.Clients.Get("runsten-5f0c9c1e8a2b4d3")
	if !ok {
		t.Fatal("no client with the account's client ID")
	}
	if w := cl.Properties.Will; w.TopicName != "runsten/status" || string(w.Payload) != "offline" || !w.Retain || w.Qos != 1 {
		t.Errorf("testament = %+v", w)
	}
	// online, and the 41 values of the state, the doors' included, the 3 states of the
	// alerts, and the 15 of the health, the unknown ones empty
	if n := len(b.takeAtLeast(t, 59)); n != 59 {
		t.Errorf("%d messages on connection, want 59", n)
	}

	// Only the value that changed.
	sts.current[vehicle] = currentWith(81)
	if err := p.Publish(context.Background(), account, vehicle); err != nil {
		t.Fatal(err)
	}
	if got := b.takeAtLeast(t, 1); len(got) != 1 || got[0] != state+"battery_level=81" {
		t.Errorf("after a change: %v, want battery_level alone", got)
	}
	if err := p.Publish(context.Background(), account, vehicle); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := b.take(); len(got) != 0 {
		t.Errorf("unchanged state published again: %v", got)
	}

	// The connection lost: paho opens it again, and the next call sends everything.
	connectedAt := st.statusOf().ConnectedAt
	cl.Stop(errors.New("network down"))
	var again []string
	eventually(t, "reconnected", func() bool {
		syncedWith(t, p, map[string][]string{account: {vehicle}}, nil)
		again = append(again, b.take()...)
		return len(again) >= 49
	})
	if s := st.statusOf(); s.Failure != publish.FailUnreachable || s.ConnectedAt.Before(connectedAt) {
		t.Errorf("status after a loss = %+v", s)
	}

	p.Close()
	eventually(t, "offline", func() bool { return b.retained()["runsten/status"] == "offline" })
}

const batteryConfig = "homeassistant/sensor/runsten_" + vehicle + "/battery_level/config"

var ex30 = publish.Model{Variant: "EX30 Extended Range", Family: "EX30", Brand: "Volvo", Year: 2024}

// deviceName reads the device's name from an entity's configuration.
func deviceName(t *testing.T, payload string) string {
	t.Helper()
	var cfg struct {
		Device struct {
			Name string `json:"name"`
		} `json:"device"`
	}
	if err := json.Unmarshal([]byte(payload), &cfg); err != nil {
		t.Fatalf("configuration %q: %v", payload, err)
	}
	return cfg.Device.Name
}

func TestScheduledStart(t *testing.T) {
	b := startBroker(t, nil, nil)
	st := newStore(brokerAt("mqtt://" + b.addr))
	sts := &states{current: map[string]core.Current{}}
	p := New(st, sts, models{vehicle: ex30}, clock.NewManual(t0), false, quiet)
	defer p.Close()
	connected(t, p, st)
	const config = "homeassistant/sensor/runsten_" + vehicle + "/scheduled_start_at/config"
	publishStart := func(start core.Value[time.Time]) {
		t.Helper()
		sts.current[vehicle] = core.Latest([]core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: core.Snapshot{
			Covers: core.FieldScheduledStart, ScheduledStart: start,
		}}})
		if err := p.Publish(context.Background(), account, vehicle); err != nil {
			t.Fatal(err)
		}
	}
	publishStart(core.Some(t0.Add(time.Hour), t0))
	eventually(t, "scheduled charge", func() bool {
		return b.retainedUnder("homeassistant/#")[config] != "" && b.retained()[state+"scheduled_start_at"] == "2026-10-04T09:00:00Z"
	})
	publishStart(core.Value[time.Time]{})
	eventually(t, "schedule cleared, sensor still configured", func() bool {
		_, retained := b.retained()[state+"scheduled_start_at"]
		return !retained && b.retainedUnder("homeassistant/#")[config] != ""
	})
}

// A cancellation reached storage but not the broker before shutdown. The new
// collector gets no vehicle reading, only the account's list and stored state.
func TestRestoreCancelledSchedule(t *testing.T) {
	b := startBroker(t, nil, nil)
	cfg := brokerAt("mqtt://" + b.addr)
	sts := &states{current: map[string]core.Current{}}
	vehicles := map[string][]string{account: {vehicle}}
	restart := func() *Publisher {
		st := newStore(cfg)
		p := New(st, sts, models{vehicle: ex30}, clock.NewManual(t0), false, quiet)
		connectedWith(t, p, st, vehicles)
		return p
	}
	snap := core.Snapshot{Covers: core.FieldScheduledStart, ScheduledStart: core.Some(t0.Add(time.Hour), t0)}
	sts.current[vehicle] = core.Latest([]core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: snap}})
	before := restart()
	eventually(t, "retained start", func() bool { return b.retained()[state+"scheduled_start_at"] != "" })
	before.Close()

	snap.ScheduledStart = core.Value[time.Time]{}
	sts.current[vehicle] = core.Latest([]core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: snap}})
	after := restart()
	defer after.Close()
	eventually(t, "cleared without a new reading", func() bool {
		_, retained := b.retained()[state+"scheduled_start_at"]
		return !retained && b.retained()["runsten/status"] == "online"
	})
}

// TestPublishDiscovery: each vehicle's entities are configured, under the discovery
// prefix, two alike telling themselves apart; a vehicle gone from the account has its
// entities and its values removed, and the other's name comes back.
func TestPublishDiscovery(t *testing.T) {
	b := startBroker(t, nil, nil)
	st := newStore(brokerAt("mqtt://" + b.addr))
	sts := &states{current: map[string]core.Current{vehicle: currentWith(80), second: currentWith(55)}}
	p := New(st, sts, models{vehicle: ex30, second: ex30}, clock.NewManual(t0), false, quiet)
	defer p.Close()
	connectedWith(t, p, st, map[string][]string{account: {vehicle}})
	if err := p.Publish(context.Background(), account, vehicle); err != nil {
		t.Fatal(err)
	}
	eventually(t, "configured", func() bool { return b.retainedUnder("homeassistant/#")[batteryConfig] != "" })
	if got := deviceName(t, b.retainedUnder("homeassistant/#")[batteryConfig]); got != "EX30 Extended Range · 2024" {
		t.Errorf("device = %q", got)
	}
	// Neither the credential's, nor the climate's, nor the software's: the vehicle tells
	// none.
	if n := len(b.retainedUnder("homeassistant/#")); n != 29 {
		t.Errorf("%d configurations, want 29", n)
	}
	// Once it tells its climate and its software, their 6 entities, the update and its
	// status.
	climate := core.Latest([]core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: core.Snapshot{
		Covers: core.FieldSoC | core.FieldEngine | core.FieldPosition | core.FieldClimate | core.FieldSoftware | core.FieldSoftwareUpdate,
		SoC:    core.Some(80.0, t0), Engine: core.Some(core.EngineStopped, t0),
		Position:     core.Some(core.Position{Lat: 59.3293, Lon: 18.0686}, t0),
		OutsideTempC: core.Some(4.5, t0),
		Software:     core.Some("2025.32.3", t0),
	}}})
	// A version alone does not confirm that no update is pending.
	partial := climate
	partial.Snapshot.Covers &^= core.FieldSoftwareUpdate
	sts.current[vehicle] = partial
	if err := p.Publish(context.Background(), account, vehicle); err != nil {
		t.Fatal(err)
	}
	eventually(t, "version without OTA", func() bool {
		return b.retained()[state+"software_version"] != "" && len(b.retainedUnder("homeassistant/#")) == 35
	})
	sts.current[vehicle] = climate
	if err := p.Publish(context.Background(), account, vehicle); err != nil {
		t.Fatal(err)
	}
	eventually(t, "climate and software configured", func() bool { return len(b.retainedUnder("homeassistant/#")) == 37 })
	if got := b.retained()[state+"software_version"]; got != "2025.32.3" {
		t.Errorf("software_version = %q", got)
	}
	if got := b.retained()[state+"outside_temp_c"]; got != "4.5" {
		t.Errorf("outside_temp_c = %q", got)
	}

	// A vehicle that covers its software but tells no version (a Polestar installing an
	// update) has no software entity: it would stay unknown.
	sts.current[second] = core.Latest([]core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: core.Snapshot{
		Covers:         core.FieldSoC | core.FieldSoftware | core.FieldSoftwareUpdate,
		SoC:            core.Some(55.0, t0),
		SoftwareUpdate: core.Some(core.SoftwareUpdate{Status: core.UpdateInstalling}, t0),
	}}})
	if err := p.Publish(context.Background(), account, second); err != nil {
		t.Fatal(err)
	}
	secondState := strings.ReplaceAll(state, vehicle, second)
	eventually(t, "second's update status", func() bool {
		return b.retained()[secondState+"software_update_status"] == string(core.UpdateInstalling)
	})
	for topic := range b.retainedUnder("homeassistant/#") {
		if strings.Contains(topic, second) && strings.Contains(topic, "software") {
			t.Errorf("software entity without a version: %s", topic)
		}
	}
	eventually(t, "two alike", func() bool {
		return deviceName(t, b.retainedUnder("homeassistant/#")[batteryConfig]) == "EX30 Extended Range · 2024 · 0b7e6a"
	})

	syncedWith(t, p, map[string][]string{account: {second}}, nil)
	eventually(t, "vehicle removed", func() bool {
		for topic := range b.retainedUnder("#") {
			if strings.Contains(topic, vehicle) {
				return false
			}
		}
		return true
	})
	secondConfig := strings.ReplaceAll(batteryConfig, vehicle, second)
	if err := p.Publish(context.Background(), account, second); err != nil {
		t.Fatal(err)
	}
	eventually(t, "its own name again", func() bool {
		return deviceName(t, b.retainedUnder("homeassistant/#")[secondConfig]) == "EX30 Extended Range · 2024"
	})
	if len(p.conns[account].removed) != 0 {
		t.Errorf("removals left: %v", p.conns[account].removed)
	}
}

// TestPublishOpenings: a vehicle that tells its doors has the entities of those it
// tells, and of the warning of a vehicle left open, which is on once it has stood parked
// and open for LeftOpenAfter.
func TestPublishOpenings(t *testing.T) {
	b := startBroker(t, nil, nil)
	st := newStore(brokerAt("mqtt://" + b.addr))
	open := core.Latest([]core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: core.Snapshot{
		Covers: core.FieldEngine | core.FieldDoors,
		Engine: core.Some(core.EngineStopped, t0),
		Doors: core.Some(core.Doors{
			Locked: core.Some(false, t0), FrontLeft: core.Some(core.Closed, t0), Tailgate: core.Some(core.Ajar, t0),
		}, t0),
	}}})
	sts := &states{
		current:   map[string]core.Current{vehicle: open},
		openSince: map[string]time.Time{vehicle: t0.Add(-publish.LeftOpenAfter)},
	}
	p := New(st, sts, models{vehicle: ex30}, clock.NewManual(t0), false, quiet)
	defer p.Close()
	connectedWith(t, p, st, map[string][]string{account: {vehicle}})
	if err := p.Publish(context.Background(), account, vehicle); err != nil {
		t.Fatal(err)
	}
	eventually(t, "left open", func() bool { return b.retained()[state+"left_open"] == "on" })
	want := map[string]string{
		"locked": "unlocked", "door_front_left": "closed", "tailgate": "ajar", "door_rear_left": "",
		"openings_read_at": "2026-10-04T08:00:00Z",
	}
	for topic, v := range want {
		if got := b.retained()[state+topic]; got != v {
			t.Errorf("%s = %q, want %q", topic, got, v)
		}
	}
	// The 29 of every vehicle, the 3 it tells, the warning and the doors' reading.
	if n := len(b.retainedUnder("homeassistant/#")); n != 34 {
		t.Errorf("%d configurations, want 34", n)
	}

	sts.openSince[vehicle] = t0.Add(-publish.LeftOpenAfter + time.Second)
	if err := p.Publish(context.Background(), account, vehicle); err != nil {
		t.Fatal(err)
	}
	eventually(t, "not yet", func() bool { return b.retained()[state+"left_open"] == "off" })

	// The doors' history not read: the state still goes out, the warning stays as it was.
	sts.openErr = errors.New("database down")
	sts.current[vehicle] = core.Latest([]core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: core.Snapshot{
		Covers: core.FieldEngine | core.FieldDoors,
		Engine: core.Some(core.EngineStopped, t0),
		Doors:  core.Some(core.Doors{Locked: core.Some(true, t0), Tailgate: core.Some(core.Closed, t0)}, t0),
	}}})
	if err := p.Publish(context.Background(), account, vehicle); err == nil || !strings.Contains(err.Error(), vehicle) {
		t.Errorf("publish with the doors not read: %v", err)
	}
	eventually(t, "state published", func() bool { return b.retained()[state+"locked"] == "locked" })
	if got := b.retained()[state+"left_open"]; got != "off" {
		t.Errorf("left_open = %q, want the previous off", got)
	}
}

// TestPublishHealthFailure: a health that cannot be read holds neither the state back nor
// removes the health published before.
func TestPublishHealthFailure(t *testing.T) {
	b := startBroker(t, nil, nil)
	st := newStore(brokerAt("mqtt://" + b.addr))
	sts := &states{
		current: map[string]core.Current{vehicle: currentWith(80)},
		health: map[string]core.CurrentHealth{vehicle: core.LatestHealth([]core.HealthRecord{{
			FetchedAt: t0, CheckedAt: t0, Health: core.Health{Covers: core.HealthService, Service: core.Some(core.ServiceDue, t0)},
		}})},
	}
	p := New(st, sts, models{}, clock.NewManual(t0), false, quiet)
	defer p.Close()
	connected(t, p, st)
	if err := p.Publish(context.Background(), account, vehicle); err != nil {
		t.Fatal(err)
	}
	eventually(t, "health retained", func() bool { return b.retained()[state+"service"] == "due" })

	sts.current[vehicle] = currentWith(70)
	sts.healthErr = errors.New("database down")
	if err := p.Publish(context.Background(), account, vehicle); err == nil {
		t.Error("the health's failure is not told")
	}
	eventually(t, "state published", func() bool { return b.retained()[state+"battery_level"] == "70" })
	if got := b.retained()[state+"service"]; got != "due" {
		t.Errorf("service after a failed read: %q", got)
	}
}

// TestPublishCredential: a vehicle read with a credential has its state and its expiry
// published, and its entities configured, at each pass, even one that reads nothing (a
// credential refused); a vehicle read without one has neither.
func TestPublishCredential(t *testing.T) {
	b := startBroker(t, nil, nil)
	st := newStore(brokerAt("mqtt://" + b.addr))
	expires := t0.Add(20 * 24 * time.Hour)
	st.setCredential(publish.Credential{ExpiresAt: expires})
	sts := &states{current: map[string]core.Current{vehicle: currentWith(80), second: currentWith(55)}}
	clk := clock.NewManual(t0)
	p := New(st, sts, models{vehicle: ex30, second: ex30}, clk, false, quiet)
	defer p.Close()

	// Before any pass reads the vehicle, its credential goes out.
	connected(t, p, st)
	eventually(t, "credential published", func() bool {
		r := b.retained()
		return r[state+"credential_status"] == "valid" && r[state+"credential_expires_at"] == "2026-10-24T08:00:00Z"
	})
	for _, id := range []string{vehicle, second} {
		if err := p.Publish(context.Background(), account, id); err != nil {
			t.Fatal(err)
		}
	}
	credentialConfig := "homeassistant/binary_sensor/runsten_" + vehicle + "/credential/config"
	eventually(t, "configured", func() bool { return len(b.retainedUnder("homeassistant/#")) == 26+2*15+4 })
	if b.retainedUnder("homeassistant/#")[credentialConfig] == "" {
		t.Error("the credential's entity is not configured")
	}
	for topic := range b.retainedUnder("#") {
		if strings.Contains(topic, second) && strings.Contains(topic, "credential") {
			t.Errorf("%s published for a vehicle read without a credential", topic)
		}
	}

	// Its state follows time and the provider, without a pass that reads the vehicle.
	clk.Advance(7 * 24 * time.Hour)
	synced(t, p, nil)
	eventually(t, "expiring", func() bool { return b.retained()[state+"credential_status"] == "expiring" })
	st.setCredential(publish.Credential{ExpiresAt: expires, RefusedAt: clk.Now()})
	synced(t, p, nil)
	eventually(t, "refused", func() bool { return b.retained()[state+"credential_status"] == "refused" })

	// A failure to read the credentials keeps what was published.
	st.mu.Lock()
	st.credsErr = errors.New("database down")
	st.mu.Unlock()
	synced(t, p, nil)
	if got := b.retained()[state+"credential_status"]; got != "refused" {
		t.Errorf("after a failed read: %q", got)
	}
	st.mu.Lock()
	st.credsErr = nil
	st.mu.Unlock()

	// Back in the account before its removal was sent: it ends with its credential.
	p.conns[account].forget([]string{second})
	synced(t, p, nil)
	eventually(t, "back", func() bool { return b.retained()[state+"credential_status"] == "refused" })
	if got := b.retained()[state+"credential_expires_at"]; got != "2026-10-24T08:00:00Z" {
		t.Errorf("expiry after coming back: %q", got)
	}
	if err := p.Publish(context.Background(), account, vehicle); err != nil {
		t.Fatal(err)
	}
	eventually(t, "read again", func() bool { return b.retainedUnder("homeassistant/#")[batteryConfig] != "" })

	// The credential removed: missing, without an expiry, its entities kept.
	st.setCredential(publish.Credential{})
	synced(t, p, nil)
	eventually(t, "missing", func() bool {
		_, expiry := b.retained()[state+"credential_expires_at"]
		return b.retained()[state+"credential_status"] == "missing" && !expiry &&
			b.retainedUnder("homeassistant/#")[credentialConfig] != ""
	})

	// Moved to a connection without a credential, it keeps its values, not its credential.
	st.mu.Lock()
	delete(st.creds, vehicle)
	st.mu.Unlock()
	synced(t, p, nil)
	eventually(t, "credential removed", func() bool {
		_, status := b.retained()[state+"credential_status"]
		_, config := b.retainedUnder("homeassistant/#")[credentialConfig]
		return !status && !config
	})
	if b.retainedUnder("homeassistant/#")[batteryConfig] == "" {
		t.Error("the vehicle's entities removed with its credential")
	}

	// Gone from the account, its credential goes with it.
	st.setCredential(publish.Credential{ExpiresAt: expires})
	synced(t, p, nil)
	eventually(t, "credential again", func() bool { return b.retained()[state+"credential_status"] == "expiring" })
	syncedWith(t, p, map[string][]string{account: {second}}, nil)
	eventually(t, "removed", func() bool {
		_, status := b.retained()[state+"credential_status"]
		_, config := b.retainedUnder("homeassistant/#")[credentialConfig]
		return !status && !config
	})
}

// TestPublishConfiguration: as a connection closes, it removes from its broker what
// the next configuration will not replace; withheld, it only says offline.
func TestPublishConfiguration(t *testing.T) {
	other := startBroker(t, nil, nil)
	for _, tt := range []struct {
		name string
		// change changes the configuration (nil: removed), or withholds the account.
		change   func(b publish.Broker) *publish.Broker
		withheld bool
		// what stays on the first broker: the configuration, the vehicle's battery level,
		// the availability.
		config, battery, status string
	}{
		{name: "withheld", withheld: true, config: "kept", battery: "80", status: "offline"},
		{name: "removed", config: "", battery: "", status: ""},
		{
			name:   "another broker",
			change: func(b publish.Broker) *publish.Broker { b.URL = "mqtt://" + other.addr; return &b },
			config: "", battery: "", status: "",
		},
		{
			name:   "another topic prefix",
			change: func(b publish.Broker) *publish.Broker { b.TopicPrefix = "cars"; return &b },
			config: "replaced", battery: "", status: "",
		},
		{
			name:   "discovery off",
			change: func(b publish.Broker) *publish.Broker { b.Discovery = false; return &b },
			config: "", battery: "80", status: "online",
		},
		{
			name:   "password changed",
			change: func(b publish.Broker) *publish.Broker { b.Password = "new"; return &b },
			config: "kept", battery: "80", status: "online",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := startBroker(t, nil, nil)
			first := brokerAt("mqtt://" + b.addr)
			st := newStore(first)
			p := New(st, &states{current: map[string]core.Current{vehicle: currentWith(80)}}, models{vehicle: ex30},
				clock.NewManual(t0), false, quiet)
			defer p.Close()
			connected(t, p, st)
			if err := p.Publish(context.Background(), account, vehicle); err != nil {
				t.Fatal(err)
			}
			eventually(t, "published", func() bool { return b.retainedUnder("homeassistant/#")[batteryConfig] != "" })
			before := b.retainedUnder("homeassistant/#")[batteryConfig]

			switch {
			case tt.withheld:
			case tt.change == nil:
				st.mu.Lock()
				delete(st.brokers, account)
				st.mu.Unlock()
			default:
				next := tt.change(first)
				next.UpdatedAt = t0.Add(time.Hour)
				st.set(*next)
			}
			synced(t, p, map[string]bool{account: tt.withheld})
			if tt.change != nil {
				connected(t, p, st)
				if err := p.Publish(context.Background(), account, vehicle); err != nil {
					t.Fatal(err)
				}
			}
			eventually(t, "the first broker as it should be", func() bool {
				r, cfg := b.retained(), b.retainedUnder("homeassistant/#")[batteryConfig]
				switch tt.config {
				case "kept":
					if cfg != before {
						return false
					}
				case "replaced":
					if cfg == "" || cfg == before {
						return false
					}
				default:
					if cfg != "" {
						return false
					}
				}
				return r[state+"battery_level"] == tt.battery && r["runsten/status"] == tt.status
			})
		})
	}
}

// TestPublishFailures: each failure to connect is told by its kind, and the next attempt
// waits a growing delay.
func TestPublishFailures(t *testing.T) {
	cert, cfg := selfSigned(t)
	ledger := &auth.Ledger{Auth: auth.AuthRules{{Username: "runsten", Password: "right", Allow: true}}}
	plain := startBroker(t, nil, ledger)
	secure := startBroker(t, cfg, nil)
	closed, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := closed.Addr().String()
	_ = closed.Close()
	trusted := x509.NewCertPool()
	trusted.AddCert(cert)

	tests := []struct {
		name       string
		url        string
		username   string
		password   string
		publicOnly bool
		roots      *x509.CertPool
		want       string // empty: connected
	}{
		{name: "credentials", url: "mqtt://" + plain.addr, username: "runsten", password: "right"},
		{name: "wrong password", url: "mqtt://" + plain.addr, username: "runsten", password: "wrong", want: publish.FailNotAuthorized},
		{name: "unreachable", url: "mqtt://" + closedAddr, want: publish.FailUnreachable},
		{name: "unknown host", url: "mqtt://broker.invalid", want: publish.FailUnreachable},
		{name: "TLS trusted", url: "mqtts://" + secure.addr, roots: trusted},
		{name: "TLS untrusted", url: "mqtts://" + secure.addr, want: publish.FailTLS},
		{name: "TLS to a plain broker", url: "mqtts://" + plain.addr, roots: trusted, want: publish.FailTLS},
		{name: "public only: loopback", url: "mqtts://" + secure.addr, roots: trusted, publicOnly: true, want: publish.FailRefusedAddress},
		{name: "public only: localhost", url: "mqtts://localhost:" + port(secure.addr), roots: trusted, publicOnly: true, want: publish.FailRefusedAddress},
		{name: "public only: no TLS", url: "mqtt://" + plain.addr, publicOnly: true, want: publish.FailRefusedAddress},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := brokerAt(tt.url)
			b.Username, b.Password = tt.username, tt.password
			st := newStore(b)
			clk := clock.NewManual(t0)
			p := New(st, &states{}, models{}, clk, tt.publicOnly, quiet)
			p.rootCAs = tt.roots
			defer p.Close()
			if tt.want == "" {
				connected(t, p, st)
				return
			}
			eventually(t, "failure "+tt.want, func() bool {
				synced(t, p, nil)
				s := st.statusOf()
				return s.Failure == tt.want && s.ConnectedAt.IsZero()
			})
			c := p.conns[account]
			eventually(t, "attempt over", func() bool { synced(t, p, nil); return c.connecting == nil })
			if c.delay != minRetry || !c.retryAt.Equal(t0.Add(minRetry)) {
				t.Errorf("delay %v, retry at %v", c.delay, c.retryAt)
			}
			clk.Advance(minRetry)
			synced(t, p, nil) // a second attempt
			eventually(t, "second attempt over", func() bool { synced(t, p, nil); return c.connecting == nil })
			if c.delay != 2*minRetry {
				t.Errorf("delay after two failures: %v", c.delay)
			}
		})
	}
}

// TestPublishErrors: a configuration that cannot be read is logged once, not read again
// until it changes; a state that cannot be read is an error; the status that could not
// be written is written again.
func TestPublishErrors(t *testing.T) {
	b := startBroker(t, nil, nil)
	st := newStore(brokerAt("mqtt://" + b.addr))
	st.readErr = errors.New("message authentication failed")
	sts := &states{err: errors.New("database down")}
	p := New(st, sts, models{}, clock.NewManual(t0), false, quiet)
	defer p.Close()
	synced(t, p, nil)
	synced(t, p, nil)
	if st.reads != 1 || len(p.conns) != 0 {
		t.Errorf("%d reads, %d connections", st.reads, len(p.conns))
	}
	st.readErr = nil
	changed := brokerAt("mqtt://" + b.addr)
	changed.UpdatedAt = t0.Add(time.Minute)
	st.writeErr = errors.New("database down")
	st.set(changed)
	eventually(t, "connected", func() bool { synced(t, p, nil); return p.conns[account].client.IsConnectionOpen() })
	st.mu.Lock()
	st.writeErr = nil
	st.mu.Unlock()
	connected(t, p, st)
	if err := p.Publish(context.Background(), account, vehicle); err == nil || !strings.Contains(err.Error(), vehicle) {
		t.Errorf("publish with a state not read: %v", err)
	}
	if err := p.Publish(context.Background(), "another", vehicle); err != nil {
		t.Errorf("publish for an account without a broker: %v", err)
	}
}

func TestFailure(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w : %w", packets.ErrorNetworkError, &net.OpError{Op: "dial", Err: errRefusedAddress}), publish.FailRefusedAddress},
		{fmt.Errorf("%w : %w", packets.ErrorNetworkError, fmt.Errorf("%w: x509", errTLS)), publish.FailTLS},
		{packets.ErrorRefusedBadUsernameOrPassword, publish.FailNotAuthorized},
		{packets.ErrorRefusedNotAuthorised, publish.FailNotAuthorized},
		{packets.ErrorRefusedIDRejected, publish.FailRejected},
		{packets.ErrorRefusedServerUnavailable, publish.FailRejected},
		{packets.ErrorRefusedBadProtocolVersion, publish.FailRejected},
		{fmt.Errorf("%w : %w", packets.ErrorNetworkError, errors.New("connection refused")), publish.FailUnreachable},
	} {
		if got := failure(tt.err); got != tt.want {
			t.Errorf("failure(%v) = %s, want %s", tt.err, got, tt.want)
		}
	}
}

func TestControl(t *testing.T) {
	open := &Publisher{}
	guarded := &Publisher{publicOnly: true}
	for _, tt := range []struct {
		addr       string
		guardedErr bool
	}{
		{"1.1.1.1:8883", false},
		{"[2606:4700:4700::1111]:8883", false},
		{"127.0.0.1:1883", true},
		{"10.0.0.5:1883", true},
		{"[::1]:1883", true},
		{"169.254.169.254:80", true},
		{"not an address", true},
	} {
		if err := open.control("tcp", tt.addr, nil); err != nil {
			t.Errorf("private brokers allowed: %s refused", tt.addr)
		}
		if err := guarded.control("tcp", tt.addr, nil); (err != nil) != tt.guardedErr {
			t.Errorf("public only: %s: %v", tt.addr, err)
		}
	}
}

func equal(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func port(addr string) string {
	_, p, _ := net.SplitHostPort(addr)
	return p
}

// selfSigned returns a certificate for 127.0.0.1 and localhost, and the TLS
// configuration of a server presenting it.
func selfSigned(t *testing.T) (*x509.Certificate, *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "broker"},
		NotBefore:    time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), NotAfter: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC),
		IPAddresses: []net.IP{netip.MustParseAddr("127.0.0.1").AsSlice(), net.IPv6loopback},
		DNSNames:    []string{"localhost"},
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	return parsed, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
}

// alerts gives the vehicle's threshold of a low battery and its night.
type alerts struct {
	threshold    int
	thresholdErr error
	night        core.Value[core.NightCheck]
	nightErr     error
}

func (a *alerts) BatteryLowThreshold(context.Context, string, string) (int, error) {
	return a.threshold, a.thresholdErr
}

func (a *alerts) NightCheck(context.Context, string, string, time.Time) (core.Value[core.NightCheck], error) {
	return a.night, a.nightErr
}

// TestPublishAlerts: battery_low is on while the parked vehicle is under its own
// threshold, not_charged while the night judged it so still stands; a failure keeps the
// state published before.
func TestPublishAlerts(t *testing.T) {
	b := startBroker(t, nil, nil)
	st := newStore(brokerAt("mqtt://" + b.addr))
	// 20 %, parked, the cable plugged in.
	cur := core.Latest([]core.Record{{FetchedAt: t0, CheckedAt: t0, Snapshot: core.Snapshot{
		Covers: core.FieldSoC | core.FieldEngine | core.FieldConnection | core.FieldCharging,
		SoC:    core.Some(20.0, t0), Engine: core.Some(core.EngineStopped, t0),
		Connection: core.Some(core.Connected, t0), Charging: core.Some(core.ChargingScheduled, t0),
	}}})
	sts := &states{current: map[string]core.Current{vehicle: cur}}
	al := &alerts{threshold: 20, night: core.Value[core.NightCheck]{OK: true, V: core.NightCheck{
		Date: t0.Truncate(24 * time.Hour), NotCharged: true, EveningSoC: 20,
	}}}
	p := New(st, sts, models{vehicle: ex30}, clock.NewManual(t0), false, quiet)
	p.WithAlerts(al)
	defer p.Close()
	connected(t, p, st)
	publish1 := func() error { return p.Publish(context.Background(), account, vehicle) }
	if err := publish1(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "not charged, not low at its threshold", func() bool {
		r := b.retained()
		return r[state+"not_charged"] == "on" && r[state+"battery_low"] == "off"
	})
	// Its own threshold raised above the state of charge.
	al.threshold = 25
	if err := publish1(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "low", func() bool { return b.retained()[state+"battery_low"] == "on" })
	// A night that was fine, and a night unknown.
	al.night.V.NotCharged = false
	if err := publish1(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "night fine", func() bool { return b.retained()[state+"not_charged"] == "off" })
	al.night = core.Value[core.NightCheck]{}
	if err := publish1(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "night unknown", func() bool { _, ok := b.retained()[state+"not_charged"]; return !ok })
	// Neither read: the state goes out, the two alerts stay as they were.
	al.night = core.Value[core.NightCheck]{OK: true, V: core.NightCheck{Date: t0.Truncate(24 * time.Hour), NotCharged: true, EveningSoC: 20}}
	if err := publish1(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "night again", func() bool { return b.retained()[state+"not_charged"] == "on" })
	al.thresholdErr, al.nightErr = errors.New("database down"), errors.New("database down")
	sts.current[vehicle] = currentWith(70)
	if err := publish1(); err == nil {
		t.Error("the alerts' failure is not told")
	}
	eventually(t, "state published", func() bool { return b.retained()[state+"battery_level"] == "70" })
	if r := b.retained(); r[state+"battery_low"] != "on" || r[state+"not_charged"] != "on" {
		t.Errorf("alerts after the failure: %q, %q, want the previous on", r[state+"battery_low"], r[state+"not_charged"])
	}
}

const (
	tripEvent = `{"vehicle_id":"` + vehicle + `","trip":{"distance_km":20,"start_position":{"latitude":59.3,"longitude":18},"start_address":"Storgatan 1"}}`
	nextTrip  = `{"vehicle_id":"` + vehicle + `","trip":{"distance_km":5,"start_position":{"latitude":59.3,"longitude":18},"start_address":null}}`
	chargeEvt = `{"vehicle_id":"` + vehicle + `","charge":{"energy_soc_kwh":11.2,"position":null,"address":null}}`
)

// TestPublishEvent: connected, a trip settled is retained under trip and published, not
// retained, under events/trip_completed; the next one replaces the retained and adds to
// the stream; disconnected, the stream's is lost and the retained one is sent at the next
// connection; without the location the object's positions and addresses are null; the
// vehicle's removal removes the retained ones; an account without a broker is passed.
func TestPublishEvent(t *testing.T) {
	ctx := context.Background()
	b := startBroker(t, nil, nil)
	st := newStore(brokerAt("mqtt://" + b.addr))
	p := New(st, &states{current: map[string]core.Current{vehicle: currentWith(80)}}, models{}, clock.NewManual(t0), false, quiet)
	defer p.Close()

	if err := p.PublishEvent(ctx, "other", vehicle, publish.KindTrip, []byte(tripEvent)); err != nil {
		t.Errorf("an account without a broker: %v", err)
	}
	// Right after the connection is opened: the retained one is sent once it is up.
	synced(t, p, nil)
	if err := p.PublishEvent(ctx, account, vehicle, publish.KindTrip, []byte(tripEvent)); err != nil {
		t.Fatal(err)
	}
	connected(t, p, st)
	eventually(t, "the retained trip at the connection", func() bool {
		synced(t, p, nil)
		return b.retained()[state+"trip"] == tripEvent
	})
	b.take()

	if err := p.PublishEvent(ctx, account, vehicle, publish.KindTrip, []byte(nextTrip)); err != nil {
		t.Fatal(err)
	}
	if err := p.PublishEvent(ctx, account, vehicle, publish.KindCharge, []byte(chargeEvt)); err != nil {
		t.Fatal(err)
	}
	// The first trip's stream message may come late, or not at all: it was published only
	// if the connection was already open. Each one expected is waited for.
	b.takeAll(t,
		state+"trip="+nextTrip, state+"events/trip_completed="+nextTrip,
		state+"charge="+chargeEvt, state+"events/charge_completed="+chargeEvt,
	)
	r := b.retained()
	if r[state+"trip"] != nextTrip || r[state+"charge"] != chargeEvt || r[state+"events/trip_completed"] != "" {
		t.Errorf("retained: %v", r)
	}

	// A connection lost: the retained ones come back, not the stream.
	cl, _ := b.Clients.Get("runsten-5f0c9c1e8a2b4d3")
	cl.Stop(errors.New("network down"))
	var again []string
	eventually(t, "reconnected", func() bool {
		synced(t, p, nil)
		again = append(again, b.take()...)
		return slices.Contains(again, state+"trip="+nextTrip) && slices.Contains(again, state+"charge="+chargeEvt)
	})
	if slices.ContainsFunc(again, func(m string) bool { return strings.HasPrefix(m, state+"events/") }) {
		t.Errorf("the stream was published again: %v", again)
	}

	// A vehicle gone from the account: its retained ones go.
	syncedWith(t, p, map[string][]string{account: {second}}, nil)
	eventually(t, "removed", func() bool {
		r := b.retained()
		_, a := r[state+"trip"]
		_, c := r[state+"charge"]
		return !a && !c || r[state+"trip"] == "" && r[state+"charge"] == ""
	})
	if r := b.retained(); r[state+"trip"] != "" || r[state+"charge"] != "" {
		t.Errorf("retained after the vehicle's removal: %v", r)
	}
}

// TestPublishEventDown: with the broker unreachable, an event is passed without a
// failure, and the retained one waits for a connection.
func TestPublishEventDown(t *testing.T) {
	st := newStore(brokerAt("mqtt://127.0.0.1:1"))
	p := New(st, &states{}, models{}, clock.NewManual(t0), false, quiet)
	defer p.Close()
	synced(t, p, nil)
	if err := p.PublishEvent(context.Background(), account, vehicle, publish.KindTrip, []byte(tripEvent)); err != nil {
		t.Errorf("event while down: %v", err)
	}
	if got := p.conns[account].settled[vehicle]; len(got) != 1 || got[0].Topic != state+"trip" || !got[0].Retained {
		t.Errorf("kept: %+v", got)
	}
}

// TestPublishEventLocation: a broker that does not publish the location gets the
// object's positions, places and addresses null; turning the location off removes the
// retained ones published with it.
func TestPublishEventLocation(t *testing.T) {
	ctx := context.Background()
	b := startBroker(t, nil, nil)
	cfg := brokerAt("mqtt://" + b.addr)
	st := newStore(cfg)
	p := New(st, &states{current: map[string]core.Current{vehicle: currentWith(80)}}, models{}, clock.NewManual(t0), false, quiet)
	defer p.Close()
	connected(t, p, st)
	if err := p.PublishEvent(ctx, account, vehicle, publish.KindTrip, []byte(tripEvent)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "published with the location", func() bool { return b.retained()[state+"trip"] == tripEvent })

	cfg.PublishLocation, cfg.UpdatedAt = false, t0.Add(time.Minute)
	st.set(cfg)
	eventually(t, "the retained trip removed with the location", func() bool {
		synced(t, p, nil)
		return b.retained()[state+"trip"] == ""
	})
	connected(t, p, st)
	if err := p.PublishEvent(ctx, account, vehicle, publish.KindTrip, []byte(tripEvent)); err != nil {
		t.Fatal(err)
	}
	want := `{"trip":{"distance_km":20,"start_address":null,"start_position":null},"vehicle_id":"` + vehicle + `"}`
	eventually(t, "published without the location", func() bool { return b.retained()[state+"trip"] == want })
}

// A trip retained with its position by a collector before (or while the broker was down
// as the location was turned off) is emptied by a connection without the location.
func TestPublishWithoutLocationEmptiesSettled(t *testing.T) {
	ctx := context.Background()
	b := startBroker(t, nil, nil)
	cfg := brokerAt("mqtt://" + b.addr)
	st := newStore(cfg)
	before := New(st, &states{current: map[string]core.Current{vehicle: currentWith(80)}}, models{}, clock.NewManual(t0), false, quiet)
	connected(t, before, st)
	if err := before.PublishEvent(ctx, account, vehicle, publish.KindTrip, []byte(tripEvent)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "published with the location", func() bool { return b.retained()[state+"trip"] == tripEvent })
	before.Close()

	cfg.PublishLocation, cfg.UpdatedAt = false, t0.Add(time.Minute)
	st.set(cfg)
	p := New(st, &states{current: map[string]core.Current{vehicle: currentWith(80)}}, models{}, clock.NewManual(t0), false, quiet)
	defer p.Close()
	// Listed by Sync only, as a vehicle whose credential is refused, which no pass reads.
	eventually(t, "the retained trip emptied", func() bool {
		syncedWith(t, p, map[string][]string{account: {vehicle}}, nil)
		return b.retained()[state+"trip"] == ""
	})
}
