package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/core"
	"runsten/internal/geocode"
)

// TestGeocoding follows the cells of two accounts: asked for by a read, claimed across
// the accounts, oldest first, claimed again once their lease is over, given up after
// the attempts, resolved within their account and never seen by the other.
func TestGeocoding(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, _ := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, _ := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	home, work := core.GeoCell{LatE4: 457640, LonE4: 48357}, core.GeoCell{LatE4: 457797, LonE4: 49270}
	at := time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC)
	const lease, attempts = 10 * time.Minute, 2

	addresses := func(account string, cells ...core.GeoCell) map[core.GeoCell]core.Address {
		t.Helper()
		got, err := s.Addresses(ctx, account, cells)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	claim := func(at time.Time) (geocode.Claim, bool) {
		t.Helper()
		c, ok, err := s.ClaimGeocoding(ctx, at, lease, attempts)
		if err != nil {
			t.Fatal(err)
		}
		return c, ok
	}

	if got := addresses(a); len(got) != 0 {
		t.Errorf("no cells: %v", got)
	}
	// A asks first, B then; asking again changes nothing.
	if got := addresses(a, home, work); len(got) != 0 {
		t.Errorf("unknown yet: %v", got)
	}
	addresses(b, home)
	addresses(a, home)

	c1, ok := claim(at)
	if !ok || c1 != (geocode.Claim{AccountID: a, Cell: home}) {
		t.Fatalf("first claim %+v, %v: A's home, the oldest", c1, ok)
	}
	c2, _ := claim(at)
	c3, _ := claim(at)
	aWork, bHome := geocode.Claim{AccountID: a, Cell: work}, geocode.Claim{AccountID: b, Cell: home}
	if got := []geocode.Claim{c2, c3}; !reflect.DeepEqual(got, []geocode.Claim{aWork, bHome}) &&
		!reflect.DeepEqual(got, []geocode.Claim{bHome, aWork}) {
		t.Errorf("claims %+v: A's work and B's home", got)
	}
	if _, ok := claim(at.Add(lease - time.Second)); ok {
		t.Error("claimed within the lease")
	}

	// Each address keeps the data it comes from, which varies from one answer to the next.
	lyon := core.Address{Text: "Rue de la République, Lyon", Source: core.AddressSource{
		Name: "openaddresses", Attribution: "© OpenAddresses contributors", URL: "https://openaddresses.io",
	}}
	if err := s.ResolveAddress(ctx, c1, lyon, at); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveAddress(ctx, geocode.Claim{AccountID: b, Cell: home}, core.Address{}, at); err != nil {
		t.Fatal(err)
	}
	if got := addresses(a, home, work); !reflect.DeepEqual(got, map[core.GeoCell]core.Address{home: lyon}) {
		t.Errorf("A's addresses %v", got)
	}
	if got := addresses(b, home); len(got) != 0 {
		t.Errorf("B's addresses %v: its home has none, A's is not its own", got)
	}

	// A's work, unresolved, is claimed again after its lease, once: then given up.
	if c, ok := claim(at.Add(lease)); !ok || c != (geocode.Claim{AccountID: a, Cell: work}) {
		t.Errorf("after the lease: %+v, %v", c, ok)
	}
	if c, ok := claim(at.Add(3 * lease)); ok {
		t.Errorf("claimed after %d attempts: %+v", attempts, c)
	}

	// A cell given back (the geocoder's quota spent) is claimed again at once, its
	// attempt not counted; given back in B's account, A's cell stays claimed.
	far := core.GeoCell{LatE4: 458000, LonE4: 49000}
	addresses(a, far)
	cf, ok := claim(at)
	if !ok || cf != (geocode.Claim{AccountID: a, Cell: far}) {
		t.Fatalf("claim of the new cell: %+v, %v", cf, ok)
	}
	if err := s.ReleaseGeocoding(ctx, geocode.Claim{AccountID: b, Cell: far}); err != nil {
		t.Fatal(err)
	}
	if c, ok := claim(at); ok {
		t.Errorf("claimed after another account gave it back: %+v", c)
	}
	for range attempts + 1 {
		if err := s.ReleaseGeocoding(ctx, cf); err != nil {
			t.Fatal(err)
		}
		if c, ok := claim(at); !ok || c != cf {
			t.Fatalf("claimed again after giving back: %+v, %v", c, ok)
		}
	}
	// An address kept before its source was (NULL) is OpenStreetMap's.
	if err := s.ResolveAddress(ctx, cf, core.Address{Text: "Rue de Lyon, Villeurbanne"}, at); err != nil {
		t.Fatal(err)
	}
	if got := addresses(a, far); !reflect.DeepEqual(got, map[core.GeoCell]core.Address{
		far: {Text: "Rue de Lyon, Villeurbanne", Source: core.OpenStreetMap},
	}) {
		t.Errorf("an address without a source: %v", got)
	}

	// Isolation: each account sees its own cells.
	count := func(account string) int {
		t.Helper()
		var n int
		if err := s.inAccount(ctx, account, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM geocoded_positions").Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count(a) != 3 || count(b) != 1 {
		t.Errorf("visible cells: A %d, B %d", count(a), count(b))
	}
}

// TestAddressesOptOut: an account that turns the addresses off loses those known, asks
// for none, and is passed over by the claims, another account's cells claimed still;
// a claim made before is not written. Back on, its positions are asked for as new ones.
func TestAddressesOptOut(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	a, _ := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	b, _ := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	home, work := core.GeoCell{LatE4: 457640, LonE4: 48357}, core.GeoCell{LatE4: 457797, LonE4: 49270}
	at := time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC)
	const lease, attempts = 10 * time.Minute, 5

	addresses := func(account string, cells ...core.GeoCell) map[core.GeoCell]core.Address {
		t.Helper()
		got, err := s.Addresses(ctx, account, cells)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	claim := func() (geocode.Claim, bool) {
		t.Helper()
		c, ok, err := s.ClaimGeocoding(ctx, at, lease, attempts)
		if err != nil {
			t.Fatal(err)
		}
		return c, ok
	}
	enabled := func(account string) bool {
		t.Helper()
		on, err := s.AddressesEnabled(ctx, account)
		if err != nil {
			t.Fatal(err)
		}
		return on
	}
	set := func(account string, on bool) {
		t.Helper()
		if err := s.SetAddressesEnabled(ctx, account, on); err != nil {
			t.Fatal(err)
		}
	}
	count := func(account string) int {
		t.Helper()
		var n int
		if err := s.inAccount(ctx, account, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM geocoded_positions").Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if !enabled(a) || !enabled(b) {
		t.Fatal("off by default")
	}
	// A's home resolved, its work claimed and in flight.
	addresses(a, home)
	c, _ := claim()
	if err := s.ResolveAddress(ctx, c, core.Address{Text: "Rue de la République, Lyon"}, at); err != nil {
		t.Fatal(err)
	}
	addresses(a, work)
	inFlight, ok := claim()
	if !ok || inFlight != (geocode.Claim{AccountID: a, Cell: work}) {
		t.Fatalf("claim %+v, %v", inFlight, ok)
	}

	set(a, false)
	set(a, false) // twice: the same
	if enabled(a) || !enabled(b) {
		t.Errorf("enabled: A %v, B %v", enabled(a), enabled(b))
	}
	if n := count(a); n != 0 {
		t.Errorf("A keeps %d cells", n)
	}
	if err := s.ResolveAddress(ctx, inFlight, core.Address{Text: "Avenue Roger Salengro, Villeurbanne"}, at); err != nil {
		t.Fatal(err)
	}
	if got := addresses(a, home, work); len(got) != 0 || count(a) != 0 {
		t.Errorf("off: %v, %d cells asked for", got, count(a))
	}
	// A cell a read racing the turning off asked for is never claimed; B's is.
	if err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO geocoded_positions (account_id, lat_e4, lon_e4, requested_at) VALUES ($1, $2, $3, now())",
			a, home.LatE4, home.LonE4)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	addresses(b, work)
	if c, ok := claim(); !ok || c != (geocode.Claim{AccountID: b, Cell: work}) {
		t.Errorf("claim %+v, %v: B's work", c, ok)
	}
	if c, ok := claim(); ok {
		t.Errorf("claimed A's cell while off: %+v", c)
	}

	// Back on: asked for again, claimed, resolved.
	set(a, true)
	if !enabled(a) {
		t.Error("still off")
	}
	addresses(a, work)
	got := map[geocode.Claim]bool{}
	for {
		c, ok := claim()
		if !ok {
			break
		}
		got[c] = true
		if err := s.ResolveAddress(ctx, c, core.Address{Text: "Somewhere"}, at); err != nil {
			t.Fatal(err)
		}
	}
	if want := map[geocode.Claim]bool{{AccountID: a, Cell: home}: true, {AccountID: a, Cell: work}: true}; !reflect.DeepEqual(got, want) {
		t.Errorf("claims back on %v, want %v", got, want)
	}
	if got := addresses(a, home, work); len(got) != 2 {
		t.Errorf("back on: %v", got)
	}
}
