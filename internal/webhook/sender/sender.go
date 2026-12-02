// Package sender delivers the webhooks' queued events (ADR 0056 §3, §6): in the
// collector, a loop takes the addresses that have a delivery due, at most Concurrency at
// once and one attempt at a time per address, posts each delivery signed, and records
// its result. The only package of the webhooks that does network.
//
// Where the instance sends to the Internet only (RUNSTEN_PRIVATE_DESTINATIONS false),
// http:// is refused before dialing, and the dialer refuses every resolved address that
// is not netguard.Public; no proxy of the environment, no redirect followed: none of them
// gets around the check.
package sender

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"sync"
	"syscall"
	"time"

	"runsten/internal/platform/clock"
	"runsten/internal/platform/netguard"
	"runsten/internal/webhook"
)

// Every is how often the sender looks for deliveries due.
const Every = 5 * time.Second

// Concurrency bounds the attempts under way, each to a different address.
const Concurrency = 4

// Lease is how long a delivery claimed is held from another attempt: the attempt's
// timeout and a margin. A collector stopped during an attempt leaves it due again after.
const Lease = time.Minute

// perAddress bounds the deliveries an address is sent in a row, before the next pass:
// an address with a long queue does not hold its slot for ever.
const perAddress = 50

// purgeEvery is how often the deliveries ended long ago are purged, and those held past
// webhook.MaxAge abandoned.
const purgeEvery = time.Hour

// Retention is how long a delivery is kept once delivered or abandoned: it holds a copy
// of a trip or a charge, with its positions.
const Retention = 30 * 24 * time.Hour

// withheldEvery is how often the accounts whose publication is withheld are asked again.
const withheldEvery = time.Minute

// maxDrained bounds what is read of a response's body, only to reuse the connection.
const maxDrained = 64 << 10

// Due is an address that has a delivery due.
type Due struct {
	AccountID  string
	EndpointID string
}

// Delivery is a delivery claimed for an attempt.
type Delivery struct {
	AccountID  string
	ID         string // the webhook-id
	EndpointID string
	URL        string
	// Secrets sign it: the address's, then the one a rotation replaced while it signs.
	Secrets  []string
	Payload  []byte
	Attempts int // made before this one
}

// Result is what an attempt came to.
type Result struct {
	At     time.Time
	Status int    // the response's, 0 without one
	Fail   string // webhook.Fail*, empty when delivered
	// Next is when to try again; zero when delivered or abandoned.
	Next time.Time
	// Gone: the address answered 410 Gone, and is disabled.
	Gone bool
	// FailingSince disables the address when it has failed every attempt since then
	// or before.
	FailingSince time.Time
	// cause is the failure's error, for the log: never the URL, whose query may hold a
	// token.
	cause error
}

// Delivered reports whether the attempt delivered.
func (r Result) Delivered() bool { return r.Fail == "" }

// Store is the queue of the deliveries, across the accounts.
type Store interface {
	// DueWebhooks are the enabled addresses that have a delivery due at at, but those of
	// the accounts and the addresses skipped, at most limit, the longest due first.
	DueWebhooks(ctx context.Context, at time.Time, skipAccounts, skipEndpoints []string, limit int) ([]Due, error)
	// ClaimWebhookDelivery takes the address's delivery due the longest, if it is still
	// enabled, and holds it until leaseUntil; false when there is none.
	ClaimWebhookDelivery(ctx context.Context, accountID, endpointID string, at, leaseUntil time.Time) (Delivery, bool, error)
	// RecordWebhookAttempt records the attempt on the delivery, and on its address: a
	// success ends its failures; a failure starts them, and disables the address (gone,
	// or failing since r.FailingSince), abandoning its deliveries pending. It reports the
	// reason the address was disabled for, if it was.
	RecordWebhookAttempt(ctx context.Context, d Delivery, r Result) (string, error)
	// AbandonWebhookDeliveries abandons, at at, the deliveries still pending that were
	// queued before queuedBefore.
	AbandonWebhookDeliveries(ctx context.Context, queuedBefore, at time.Time) (int, error)
	// PurgeWebhookDeliveries deletes the deliveries ended before before.
	PurgeWebhookDeliveries(ctx context.Context, before time.Time) (int, error)
}

// Withheld tells the accounts whose publication is withheld (collector.Reads.NoPublish):
// their deliveries stay due, sent when it is lifted.
type Withheld func(ctx context.Context) (map[string]bool, error)

// Sender posts the deliveries due.
type Sender struct {
	st       Store
	withheld Withheld
	clk      clock.Clock
	// wall dates the signatures: the receiver checks webhook-timestamp against its own
	// time, which an accelerated clk (the collector's in development) would miss.
	wall       clock.Clock
	log        *slog.Logger
	client     *http.Client
	userAgent  string
	publicOnly bool
	jitter     func() float64
	timeout    time.Duration // an attempt's: webhook.Timeout

	mu   sync.Mutex
	busy map[string]bool // the addresses an attempt is under way to
	wg   sync.WaitGroup

	held      map[string]bool
	heldKnown bool
	heldAt    time.Time
	purgedAt  time.Time
}

var (
	errRefusedAddress = errors.New("the address is not public")
	errScheme         = errors.New("http:// refused: the instance sends over TLS only")
)

// New creates a sender. version goes into the User-Agent. publicOnly refuses http:// and
// the addresses of a private network (RUNSTEN_PRIVATE_DESTINATIONS false). withheld may
// be nil: no account is.
func New(st Store, withheld Withheld, clk clock.Clock, version string, publicOnly bool, log *slog.Logger) *Sender {
	s := &Sender{
		st: st, withheld: withheld, clk: clk, wall: clock.Real{}, log: log, userAgent: "Runsten-Webhooks/" + version,
		publicOnly: publicOnly, jitter: func() float64 { return rand.Float64()*2 - 1 }, //nolint:gosec // a delay's jitter
		timeout: webhook.Timeout, busy: map[string]bool{},
	}
	s.client = s.newClient(nil)
	return s
}

// newClient is the client of the attempts: its own dialer, no proxy, no redirect, TLS
// 1.2 at least verified against rootCAs (nil: the system's).
func (s *Sender) newClient(rootCAs *x509.CertPool) *http.Client {
	d := &net.Dialer{Timeout: s.timeout, Control: s.control}
	return &http.Client{
		Timeout: s.timeout,
		Transport: &http.Transport{
			Proxy: nil, DialContext: d.DialContext, ForceAttemptHTTP2: true,
			TLSClientConfig:     &tls.Config{RootCAs: rootCAs, MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout: s.timeout, MaxIdleConnsPerHost: 1, IdleConnTimeout: time.Minute,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// control refuses, where the instance sends to the Internet only, an address of a
// private network: checked on each address the name resolved to, as it is dialed.
func (s *Sender) control(_, address string, _ syscall.RawConn) error {
	if !s.publicOnly {
		return nil
	}
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !netguard.Public(ap.Addr()) {
		return errRefusedAddress
	}
	return nil
}

// Run sends until ctx is done, then waits for the attempts under way.
func (s *Sender) Run(ctx context.Context) {
	t := time.NewTicker(Every)
	defer t.Stop()
	defer s.wg.Wait()
	for {
		s.Pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass starts an attempt for each address due, up to Concurrency under way, and does
// the hourly purge. It does not wait for the attempts (Wait).
func (s *Sender) Pass(ctx context.Context) {
	now := s.clk.Now()
	if now.Sub(s.purgedAt) >= purgeEvery {
		s.purgedAt = now
		s.purge(ctx, now)
	}
	s.mu.Lock()
	free := Concurrency - len(s.busy)
	busy := make([]string, 0, len(s.busy))
	for ep := range s.busy {
		busy = append(busy, ep)
	}
	s.mu.Unlock()
	if free <= 0 {
		return
	}
	withheld, ok := s.withheldAccounts(ctx, now)
	if !ok {
		return
	}
	due, err := s.st.DueWebhooks(ctx, now, withheld, busy, free)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("webhooks: deliveries due not read", "err", err)
		}
		return
	}
	for _, d := range due {
		s.mu.Lock()
		s.busy[d.EndpointID] = true
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() { s.mu.Lock(); delete(s.busy, d.EndpointID); s.mu.Unlock() }()
			s.drain(ctx, d)
		}()
	}
}

// Wait waits for the attempts under way.
func (s *Sender) Wait() { s.wg.Wait() }

// withheldAccounts are the accounts withheld, asked at most every withheldEvery: the
// previous answer holds while it cannot be had. Until a first answer, nothing is sent:
// false.
func (s *Sender) withheldAccounts(ctx context.Context, now time.Time) ([]string, bool) {
	if s.withheld != nil && (!s.heldKnown || now.Sub(s.heldAt) >= withheldEvery) {
		held, err := s.withheld(ctx)
		if err != nil {
			s.log.Warn("webhooks: withheld accounts not read, the previous ones hold", "err", err)
		} else {
			s.held, s.heldKnown, s.heldAt = held, true, now
		}
	}
	if s.withheld != nil && !s.heldKnown {
		return nil, false
	}
	out := make([]string, 0, len(s.held))
	for account, h := range s.held {
		if h {
			out = append(out, account)
		}
	}
	return out, true
}

// purge abandons the deliveries held past their calendar, and deletes those ended long
// ago.
func (s *Sender) purge(ctx context.Context, now time.Time) {
	if n, err := s.st.AbandonWebhookDeliveries(ctx, now.Add(-webhook.MaxAge), now); err != nil && ctx.Err() == nil {
		s.log.Warn("webhooks: deliveries held too long not abandoned", "err", err)
	} else if n > 0 {
		s.log.Info("webhooks: deliveries held too long abandoned", "deliveries", n)
	}
	if n, err := s.st.PurgeWebhookDeliveries(ctx, now.Add(-Retention)); err != nil && ctx.Err() == nil {
		s.log.Warn("webhooks: deliveries not purged", "err", err)
	} else if n > 0 {
		s.log.Info("webhooks: deliveries purged", "deliveries", n)
	}
}

// drain sends the address's deliveries due, one after the other, until none is due, one
// fails, or perAddress were sent: an address that fails is tried again at the next pass.
func (s *Sender) drain(ctx context.Context, due Due) {
	for range perAddress {
		if ctx.Err() != nil {
			return
		}
		now := s.clk.Now()
		d, ok, err := s.st.ClaimWebhookDelivery(ctx, due.AccountID, due.EndpointID, now, now.Add(Lease))
		if err != nil {
			if ctx.Err() == nil {
				s.log.Warn("webhooks: delivery not claimed", "account", due.AccountID, "webhook", due.EndpointID, "err", err)
			}
			return
		}
		if !ok {
			return
		}
		r := s.attempt(ctx, d)
		reason, err := s.st.RecordWebhookAttempt(context.WithoutCancel(ctx), d, r)
		if err != nil {
			s.log.Warn("webhooks: attempt not recorded", "account", d.AccountID, "webhook", d.EndpointID, "delivery", d.ID, "err", err)
			return
		}
		if reason != "" {
			s.log.Warn("webhooks: address disabled", "account", d.AccountID, "webhook", d.EndpointID, "reason", reason)
		}
		if !r.Delivered() {
			s.log.Info("webhooks: attempt failed", "account", d.AccountID, "webhook", d.EndpointID, "delivery", d.ID,
				"attempt", d.Attempts+1, "failure", r.Fail, "status", r.Status, "abandoned", r.Next.IsZero(), "err", r.cause)
			return
		}
	}
}

// attempt posts the delivery, and tells what it came to.
func (s *Sender) attempt(ctx context.Context, d Delivery) Result {
	status, err := s.post(ctx, d)
	now := s.clk.Now()
	r := Result{At: now, Status: status, FailingSince: now.Add(-webhook.FailingFor)}
	switch {
	case err == nil && status >= 200 && status < 300:
		return r
	case err != nil:
		r.Fail, r.cause = failure(err), withoutURL(err)
	case status >= 300 && status < 400:
		r.Fail = webhook.FailRedirect
	default:
		r.Fail, r.Gone = webhook.FailHTTPStatus, status == http.StatusGone
	}
	if delay, ok := webhook.Next(d.Attempts+1, s.jitter()); ok && !r.Gone {
		r.Next = now.Add(delay)
	}
	return r
}

// post sends the delivery and returns the response's status.
func (s *Sender) post(ctx context.Context, d Delivery) (int, error) {
	u, err := url.Parse(d.URL)
	if err != nil {
		return 0, fmt.Errorf("address: %w", err)
	}
	if s.publicOnly && u.Scheme != "https" {
		return 0, errScheme
	}
	at := s.wall.Now()
	sig, err := webhook.Sign(d.Secrets, d.ID, at, d.Payload)
	if err != nil {
		return 0, err //nolint:wrapcheck // ErrSecret names it
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(d.Payload))
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", s.userAgent)
	req.Header.Set(webhook.HeaderID, d.ID)
	req.Header.Set(webhook.HeaderTimestamp, strconv.FormatInt(at.Unix(), 10))
	req.Header.Set(webhook.HeaderSignature, sig)
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, err //nolint:wrapcheck // classified by failure
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrained))
	return resp.StatusCode, nil
}

// withoutURL is err without the URL a url.Error names.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// failure is the kind of an attempt's error.
func failure(err error) string {
	var netErr net.Error
	var certErr *tls.CertificateVerificationError
	var alert tls.AlertError
	var record tls.RecordHeaderError
	var unknownAuth x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.Is(err, errRefusedAddress), errors.Is(err, errScheme):
		return webhook.FailRefusedAddress
	case errors.As(err, &certErr), errors.As(err, &alert), errors.As(err, &record), errors.As(err, &unknownAuth),
		errors.As(err, &hostname), errors.As(err, &invalid):
		return webhook.FailTLS
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return webhook.FailTimeout
	}
	return webhook.FailUnreachable
}
