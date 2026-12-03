package sender

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"runsten/internal/platform/clock"
	"runsten/internal/webhook"
)

const secret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw" //nolint:gosec // Standard Webhooks' public test vector

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// memStore is a queue in memory: deliveries by address, the oldest first.
type memStore struct {
	mu        sync.Mutex
	pending   map[string][]Delivery // by address
	results   []Result
	recorded  []Delivery
	skipped   [][]string // the accounts skipped, by call of DueWebhooks
	abandoned time.Time
	purged    time.Time
}

func newMemStore(ds ...Delivery) *memStore {
	m := &memStore{pending: map[string][]Delivery{}}
	for _, d := range ds {
		m.pending[d.EndpointID] = append(m.pending[d.EndpointID], d)
	}
	return m
}

func (m *memStore) DueWebhooks(_ context.Context, _ time.Time, skipAccounts, skipEndpoints []string, limit int) ([]Due, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.skipped = append(m.skipped, slices.Clone(skipAccounts))
	var out []Due
	for _, ep := range slices.Sorted(func(yield func(string) bool) {
		for ep := range m.pending {
			if !yield(ep) {
				return
			}
		}
	}) {
		ds := m.pending[ep]
		if len(ds) == 0 || slices.Contains(skipEndpoints, ep) || slices.Contains(skipAccounts, ds[0].AccountID) {
			continue
		}
		if len(out) < limit {
			out = append(out, Due{AccountID: ds[0].AccountID, EndpointID: ep})
		}
	}
	return out, nil
}

func (m *memStore) ClaimWebhookDelivery(_ context.Context, _, endpointID string, _, _ time.Time) (Delivery, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ds := m.pending[endpointID]
	if len(ds) == 0 {
		return Delivery{}, false, nil
	}
	m.pending[endpointID] = ds[1:]
	return ds[0], true, nil
}

func (m *memStore) RecordWebhookAttempt(_ context.Context, d Delivery, r Result) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recorded, m.results = append(m.recorded, d), append(m.results, r)
	if r.Gone {
		return "gone", nil
	}
	return "", nil
}

func (m *memStore) AbandonWebhookDeliveries(_ context.Context, before, _ time.Time) (int, error) {
	m.abandoned = before
	return 0, nil
}

func (m *memStore) PurgeWebhookDeliveries(_ context.Context, before time.Time) (int, error) {
	m.purged = before
	return 0, nil
}

func newSender(st Store, publicOnly bool) *Sender {
	s := New(st, nil, clock.NewManual(t0), "1.2.3", publicOnly, slog.New(slog.DiscardHandler))
	s.jitter = func() float64 { return 0 }
	s.wall = clock.NewManual(t0)
	return s
}

func delivery(endpoint, url string) Delivery {
	return Delivery{
		AccountID: "acc", ID: "dlv-" + endpoint, EndpointID: endpoint, URL: url, Secrets: []string{secret},
		Payload: []byte(`{"type":"trip.completed"}`),
	}
}

// send runs one pass and waits for its attempts.
func send(t *testing.T, s *Sender) {
	t.Helper()
	s.Pass(context.Background())
	s.Wait()
}

func only(t *testing.T, st *memStore) Result {
	t.Helper()
	if len(st.results) != 1 {
		t.Fatalf("%d attempts recorded, want 1", len(st.results))
	}
	return st.results[0]
}

func TestDelivered(t *testing.T) {
	var got http.Header
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, body = r.Header.Clone(), must(io.ReadAll(r.Body))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	d := delivery("ep1", srv.URL+"/hook?token=x")
	d.Secrets = []string{secret, "whsec_c2Vjb25k"}
	st := newMemStore(d)
	send(t, newSender(st, false))

	r := only(t, st)
	if !r.Delivered() || r.Status != http.StatusNoContent || !r.Next.IsZero() || !r.At.Equal(t0) {
		t.Errorf("result %+v", r)
	}
	if !r.FailingSince.Equal(t0.Add(-webhook.FailingFor)) {
		t.Errorf("FailingSince %v", r.FailingSince)
	}
	wantSig, _ := webhook.Sign(d.Secrets, d.ID, t0, d.Payload)
	for h, want := range map[string]string{
		"Content-Type": "application/json", "User-Agent": "Runsten-Webhooks/1.2.3", "Webhook-Id": "dlv-ep1",
		"Webhook-Timestamp": strconv.FormatInt(t0.Unix(), 10), "Webhook-Signature": wantSig,
	} {
		if got.Get(h) != want {
			t.Errorf("%s = %q, want %q", h, got.Get(h), want)
		}
	}
	if string(body) != string(d.Payload) {
		t.Errorf("body %s", body)
	}
}

func TestFailures(t *testing.T) {
	var redirected atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/target", http.StatusFound)
		case "/target":
			redirected.Store(true)
		case "/gone":
			w.WriteHeader(http.StatusGone)
		case "/slow":
			time.Sleep(300 * time.Millisecond)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	tlsSrv := httptest.NewTLSServer(http.NotFoundHandler())
	defer tlsSrv.Close()

	for _, tc := range []struct {
		name     string
		url      string
		attempts int
		fail     string
		status   int
		next     time.Duration // 0: abandoned
		gone     bool
	}{
		{"server error", srv.URL + "/error", 0, webhook.FailHTTPStatus, 500, time.Minute, false},
		{"second failure", srv.URL + "/error", 1, webhook.FailHTTPStatus, 500, 5 * time.Minute, false},
		{"last attempt", srv.URL + "/error", len(webhook.Schedule), webhook.FailHTTPStatus, 500, 0, false},
		{"gone", srv.URL + "/gone", 0, webhook.FailHTTPStatus, 410, 0, true},
		{"redirect not followed", srv.URL + "/redirect", 0, webhook.FailRedirect, 302, time.Minute, false},
		{"unreachable", closedURL, 0, webhook.FailUnreachable, 0, time.Minute, false},
		{"certificate unknown", tlsSrv.URL, 0, webhook.FailTLS, 0, time.Minute, false},
		{"timeout", srv.URL + "/slow", 0, webhook.FailTimeout, 0, time.Minute, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := delivery("ep1", tc.url)
			d.Attempts = tc.attempts
			st := newMemStore(d)
			s := newSender(st, false)
			if tc.fail == webhook.FailTimeout {
				s.timeout = 100 * time.Millisecond // the others keep the default: a slow runner's handshake is no timeout
			}
			s.client = s.newClient(nil)
			send(t, s)
			r := only(t, st)
			want := time.Time{}
			if tc.next > 0 {
				want = t0.Add(tc.next)
			}
			if r.cause != nil && strings.Contains(r.cause.Error(), tc.url) {
				t.Errorf("the cause names the URL: %v", r.cause)
			}
			if r.Fail != tc.fail || r.Status != tc.status || !r.Next.Equal(want) || r.Gone != tc.gone || r.Delivered() {
				t.Errorf("result %+v, want %s %d next %v gone %v", r, tc.fail, tc.status, want, tc.gone)
			}
		})
	}
	if redirected.Load() {
		t.Error("the redirect was followed")
	}
}

// Where the instance sends to the Internet only, neither http:// nor a private address
// is tried.
func TestPublicOnly(t *testing.T) {
	var hits atomic.Int32
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) })
	plain := httptest.NewServer(h)
	defer plain.Close()
	tlsSrv := httptest.NewTLSServer(h)
	defer tlsSrv.Close()
	for _, url := range []string{plain.URL, tlsSrv.URL} {
		st := newMemStore(delivery("ep1", url))
		s := newSender(st, true)
		s.client = s.newClient(tlsSrv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs)
		send(t, s)
		if r := only(t, st); r.Fail != webhook.FailRefusedAddress {
			t.Errorf("%s: %+v", url, r)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests reached a private address", hits.Load())
	}
	// The same TLS server, the instance accepting private addresses: delivered.
	st := newMemStore(delivery("ep1", tlsSrv.URL))
	s := newSender(st, false)
	s.client = s.newClient(tlsSrv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs)
	send(t, s)
	if r := only(t, st); !r.Delivered() {
		t.Errorf("private TLS: %+v", r)
	}
}

// An address that fails stops there: the next of its deliveries waits for the next pass.
// One that answers is sent its deliveries in a row.
func TestDrain(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	var ds []Delivery
	for i := range 3 {
		ok, bad := delivery("ok", srv.URL+"/ok"), delivery("bad", srv.URL+"/fail")
		ok.ID, bad.ID = ok.ID+strconv.Itoa(i), bad.ID+strconv.Itoa(i)
		ds = append(ds, ok, bad)
	}
	st := newMemStore(ds...)
	send(t, newSender(st, false))
	var ok, bad int
	for _, d := range st.recorded {
		if d.EndpointID == "ok" {
			ok++
		} else {
			bad++
		}
	}
	if ok != 3 || bad != 1 {
		t.Errorf("sent %d to ok, %d to bad; want 3 and 1", ok, bad)
	}
}

// At most Concurrency attempts at once, one per address; the addresses busy are skipped
// by the next pass, and the accounts withheld by every pass.
func TestConcurrency(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var now, peak atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		n := now.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		<-release
		now.Add(-1)
	}))
	defer srv.Close()
	defer unblock() // before Close: a failed wait leaves no handler blocked
	var ds []Delivery
	for i := range Concurrency + 2 {
		ds = append(ds, delivery("ep"+strconv.Itoa(i), srv.URL))
	}
	held := delivery("held", srv.URL)
	held.AccountID = "withheld"
	st := newMemStore(append(ds, held)...)
	s := newSender(st, false)
	s.withheld = func(context.Context) (map[string]bool, error) {
		return map[string]bool{"withheld": true, "lifted": false}, nil
	}
	ctx := context.Background()
	s.Pass(ctx)
	waitFor(t, func() bool { return now.Load() == Concurrency })
	s.Pass(ctx) // all slots busy: nothing more
	unblock()
	s.Wait()
	s.Pass(ctx)
	s.Wait()
	if peak.Load() != Concurrency {
		t.Errorf("peak %d, want %d", peak.Load(), Concurrency)
	}
	if len(st.recorded) != Concurrency+2 {
		t.Errorf("%d sent, want %d", len(st.recorded), Concurrency+2)
	}
	for _, d := range st.recorded {
		if d.AccountID == "withheld" {
			t.Error("a withheld account's delivery was sent")
		}
	}
	for _, skipped := range st.skipped {
		if !slices.Equal(skipped, []string{"withheld"}) {
			t.Errorf("accounts skipped %v", skipped)
		}
	}
}

// Nothing is sent before the accounts withheld are first known; then the previous
// answer holds while they cannot be read.
func TestWithheldUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	st := newMemStore(delivery("ep", srv.URL))
	s := newSender(st, false)
	fail := true
	s.withheld = func(context.Context) (map[string]bool, error) {
		if fail {
			return nil, errors.New("policy unreadable")
		}
		return map[string]bool{}, nil
	}
	send(t, s)
	if len(st.recorded) != 0 {
		t.Fatalf("%d sent before the accounts withheld were known", len(st.recorded))
	}
	fail = false
	send(t, s)
	if len(st.recorded) != 1 {
		t.Errorf("%d sent once known, want 1", len(st.recorded))
	}

	// No policy: no account withheld, nil.
	st = newMemStore(delivery("ep", srv.URL))
	s = newSender(st, false)
	s.withheld = func(context.Context) (map[string]bool, error) { return nil, nil }
	send(t, s)
	if len(st.recorded) != 1 {
		t.Errorf("%d sent without a policy, want 1", len(st.recorded))
	}

	// A refresh that fails keeps the accounts withheld before.
	st = newMemStore(delivery("ep", srv.URL))
	clk := clock.NewManual(t0)
	s = New(st, nil, clk, "1.2.3", false, slog.New(slog.DiscardHandler))
	fail = false
	s.withheld = func(context.Context) (map[string]bool, error) {
		if fail {
			return nil, errors.New("policy unreadable")
		}
		return map[string]bool{"acc": true}, nil
	}
	send(t, s)
	fail = true
	clk.Advance(withheldEvery)
	send(t, s)
	if len(st.recorded) != 0 || len(st.skipped) != 2 || !slices.Equal(st.skipped[1], []string{"acc"}) {
		t.Errorf("after a failed refresh: %d sent, accounts skipped %v", len(st.recorded), st.skipped)
	}
}

func TestPurge(t *testing.T) {
	st := newMemStore()
	send(t, newSender(st, false))
	if !st.abandoned.Equal(t0.Add(-webhook.MaxAge)) || !st.purged.Equal(t0.Add(-Retention)) {
		t.Errorf("abandoned before %v, purged before %v", st.abandoned, st.purged)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) { //nolint:forbidigo // real time: an HTTP server
		if ok() {
			return
		}
	}
	t.Fatal("timed out")
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
