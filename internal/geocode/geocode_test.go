package geocode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"runsten/internal/core"
	"runsten/internal/platform/clock"
)

type fakeStore struct {
	pending  []Claim
	claims   []time.Time
	resolved map[Claim]core.Address
	released []Claim
	failSave error
}

func (s *fakeStore) ClaimGeocoding(_ context.Context, at time.Time, lease time.Duration, maxAttempts int) (Claim, bool, error) {
	if lease != DefaultParams().Lease || maxAttempts != DefaultParams().MaxAttempts {
		return Claim{}, false, errors.New("unexpected params")
	}
	s.claims = append(s.claims, at)
	if len(s.pending) == 0 {
		return Claim{}, false, nil
	}
	c := s.pending[0]
	s.pending = s.pending[1:]
	return c, true, nil
}

func (s *fakeStore) ResolveAddress(_ context.Context, c Claim, address core.Address, _ time.Time) error {
	if s.failSave != nil {
		return s.failSave
	}
	s.resolved[c] = address
	return nil
}

func (s *fakeStore) ReleaseGeocoding(_ context.Context, c Claim) error {
	s.released = append(s.released, c)
	return nil
}

type fakeGeocoder struct {
	asked []core.Position
	err   error
}

// lyon is the fake geocoder's answer, from another source than OpenStreetMap.
var lyon = core.Address{
	Text:   "Rue de la République, Lyon",
	Source: core.AddressSource{Name: "openaddresses", Attribution: "© OpenAddresses contributors"},
}

func (g *fakeGeocoder) Reverse(_ context.Context, p core.Position) (core.Address, error) {
	g.asked = append(g.asked, p)
	if g.err != nil {
		return core.Address{}, g.err
	}
	return lyon, nil
}

func TestOnce(t *testing.T) {
	ctx := context.Background()
	clk := clock.NewManual(time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC))
	home := Claim{AccountID: "a", Cell: core.GeoCell{LatE4: 457640, LonE4: 48357}}

	s := &fakeStore{pending: []Claim{home}, resolved: map[Claim]core.Address{}}
	g := &fakeGeocoder{}
	var logs bytes.Buffer
	// No time in the log: its digits could pass for a coordinate.
	noTime := func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}
	w := New(s, g, clk, DefaultParams(), slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{ReplaceAttr: noTime})))
	if worked, err := w.Once(ctx); !worked || err != nil {
		t.Fatalf("once = %v, %v", worked, err)
	}
	if len(g.asked) != 1 || g.asked[0] != (core.Position{Lat: 45.764, Lon: 4.8357}) {
		t.Errorf("asked %v: the center of the cell", g.asked)
	}
	if s.resolved[home] != lyon || !s.claims[0].Equal(clk.Now()) {
		t.Errorf("resolved %v, claimed at %v", s.resolved, s.claims)
	}
	// Nothing left: nothing asked.
	if worked, err := w.Once(ctx); worked || err != nil || len(g.asked) != 1 {
		t.Errorf("idle once = %v, %v, asked %d", worked, err, len(g.asked))
	}

	// The geocoder fails: the cell is left to its lease, and the log tells no position.
	s.pending, g.err = []Claim{home}, errors.New("503 from the geocoder")
	delete(s.resolved, home)
	if worked, err := w.Once(ctx); !worked || err != nil {
		t.Errorf("failing geocoder: %v, %v", worked, err)
	}
	if _, ok := s.resolved[home]; ok {
		t.Error("resolved after a failure")
	}
	if !strings.Contains(logs.String(), "503") || strings.Contains(logs.String(), "45.76") || strings.Contains(logs.String(), "4.83") {
		t.Errorf("log %q", logs.String())
	}

	// The store fails to save: an error.
	s.pending, g.err, s.failSave = []Claim{home}, nil, errors.New("database down")
	if _, err := w.Once(ctx); err == nil {
		t.Error("no error when the address is not saved")
	}
}

// TestQuota: the geocoder's quota is spent. The cell is given back without counting the
// attempt, and nothing is claimed until the pause is over: QuotaPause, or the provider's
// Retry-After when longer.
func TestQuota(t *testing.T) {
	ctx := context.Background()
	clk := clock.NewManual(time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC))
	home := Claim{AccountID: "a", Cell: core.GeoCell{LatE4: 457640, LonE4: 48357}}
	s := &fakeStore{pending: []Claim{home}, resolved: map[Claim]core.Address{}}
	g := &fakeGeocoder{err: fmt.Errorf("reverse geocoding: %w", &QuotaError{Status: 402})}
	w := New(s, g, clk, DefaultParams(), slog.New(slog.DiscardHandler))
	if worked, err := w.Once(ctx); !worked || err != nil {
		t.Fatalf("once = %v, %v", worked, err)
	}
	if len(s.released) != 1 || s.released[0] != home || len(s.resolved) != 0 {
		t.Fatalf("released %v, resolved %v: the cell given back", s.released, s.resolved)
	}
	if got := w.PausedUntil(); !got.Equal(clk.Now().Add(DefaultParams().QuotaPause)) {
		t.Errorf("paused until %v", got)
	}
	s.pending, g.err = []Claim{home}, nil
	clk.Advance(DefaultParams().QuotaPause - time.Second)
	if worked, err := w.Once(ctx); worked || err != nil || len(s.claims) != 1 {
		t.Errorf("paused: once = %v, %v, %d claims", worked, err, len(s.claims))
	}
	clk.Advance(time.Second)
	if worked, err := w.Once(ctx); !worked || err != nil || s.resolved[home].Text == "" {
		t.Errorf("after the pause: once = %v, %v, resolved %v", worked, err, s.resolved)
	}

	// A Retry-After longer than the pause holds.
	s.pending, g.err = []Claim{home}, &QuotaError{Status: 429, RetryAfter: 2 * time.Hour}
	if _, err := w.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if got := w.PausedUntil(); !got.Equal(clk.Now().Add(2 * time.Hour)) {
		t.Errorf("paused until %v, want Retry-After's 2 hours", got)
	}
}

// TestQuotaNoPause: Params without QuotaPause, and no Retry-After: the default pause,
// never a request per Interval against a spent quota.
func TestQuotaNoPause(t *testing.T) {
	clk := clock.NewManual(time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC))
	home := Claim{AccountID: "a", Cell: core.GeoCell{LatE4: 457640, LonE4: 48357}}
	s := &fakeStore{pending: []Claim{home}, resolved: map[Claim]core.Address{}}
	g := &fakeGeocoder{err: &QuotaError{Status: 402}}
	params := DefaultParams()
	params.QuotaPause = 0
	w := New(s, g, clk, params, slog.New(slog.DiscardHandler))
	if _, err := w.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := w.PausedUntil(); !got.Equal(clk.Now().Add(DefaultParams().QuotaPause)) {
		t.Errorf("paused until %v, want the default pause", got)
	}
}

func TestStatusError(t *testing.T) {
	for _, tt := range []struct {
		status     int
		retryAfter string
		quota      bool
		wait       time.Duration
	}{
		{402, "", true, 0},
		{429, "120", true, 2 * time.Minute},
		{429, "soon", true, 0},
		{503, "", false, 0},
		{401, "", false, 0},
	} {
		err := StatusError(tt.status, tt.retryAfter)
		var q *QuotaError
		if errors.As(err, &q) != tt.quota || (tt.quota && (q.Status != tt.status || q.RetryAfter != tt.wait)) {
			t.Errorf("%d %q: %v", tt.status, tt.retryAfter, err)
		}
		if !strings.Contains(err.Error(), strconv.Itoa(tt.status)) {
			t.Errorf("%d: %q does not tell the status", tt.status, err)
		}
	}
}

func TestAddress(t *testing.T) {
	for _, tt := range []struct {
		name       string
		components map[string]string
		full, want string
	}{
		{"street and city", map[string]string{"house_number": "12", "road": "Rue de la République", "suburb": "2e Arrondissement", "city": "Lyon", "country": "France"}, "", "Rue de la République, Lyon"},
		{"a village", map[string]string{"road": "Route de Genas", "village": "Chassieu"}, "", "Route de Genas, Chassieu"},
		{"no street", map[string]string{"suburb": "Croix-Luizet", "city": "Villeurbanne"}, "", "Croix-Luizet, Villeurbanne"},
		{"the same twice", map[string]string{"place": "Lyon", "city": "Lyon"}, "", "Lyon"},
		{"no details", nil, "Parc de la Tête d'Or, Lyon, Métropole de Lyon, France", "Parc de la Tête d'Or, Lyon"},
		{"nothing", nil, "", ""},
	} {
		if got := Address(tt.components, tt.full); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// claimSignal tells each claim on a channel, for Run's goroutine.
type claimSignal struct{ claimed chan struct{} }

func (s claimSignal) ClaimGeocoding(context.Context, time.Time, time.Duration, int) (Claim, bool, error) {
	select {
	case s.claimed <- struct{}{}:
	default:
	}
	return Claim{}, false, nil
}

func (claimSignal) ResolveAddress(context.Context, Claim, core.Address, time.Time) error { return nil }

func (claimSignal) ReleaseGeocoding(context.Context, Claim) error { return nil }

func TestRunStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := claimSignal{claimed: make(chan struct{}, 1)}
	w := New(s, &fakeGeocoder{}, clock.Real{}, DefaultParams(), slog.New(slog.DiscardHandler))
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	select {
	case <-s.claimed: // the first claim comes at once
	case <-time.After(5 * time.Second):
		t.Fatal("Run never claimed")
	}
	cancel()
	<-done
}

func TestCountry(t *testing.T) {
	for code, want := range map[string]string{"se": "SE", "FR": "FR", "": "", "s": "", "swe": "", "s1": "", "é": ""} {
		if got := Country(map[string]string{"country_code": code, "country": "Sweden"}); got != want {
			t.Errorf("%q: %q, want %q", code, got, want)
		}
	}
}
