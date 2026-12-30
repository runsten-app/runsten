package store

import (
	"cmp"
	"context"
	"maps"
	"reflect"
	"slices"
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
	}, Country: "FR"}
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

// An address resolved before its country was kept is asked for again, once, when its
// country matters; one whose geocoder tells no country is not, nor one still unresolved.
func TestAddressCountries(t *testing.T) {
	s, dbURL := testStore(t)
	ctx := context.Background()
	account, _ := newVehicle(t, s, "token-a", "YV1AAAAAAAAAAAAA1")
	other, _ := newVehicle(t, s, "token-b", "YV1BBBBBBBBBBBBB1")
	pump, office, sea := core.GeoCell{LatE4: 593326, LonE4: 180649}, core.GeoCell{LatE4: 594000, LonE4: 181000}, core.GeoCell{LatE4: 590000, LonE4: 190000}
	cells := []core.GeoCell{pump, office, sea}
	resolve := func(account string, c core.GeoCell, country string) {
		t.Helper()
		if err := s.ResolveAddress(ctx, geocode.Claim{AccountID: account, Cell: c},
			core.Address{Text: "Sveavägen, Stockholm", Source: core.OpenStreetMap, Country: country}, t0); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range []string{account, other} {
		if _, err := s.Addresses(ctx, a, cells); err != nil {
			t.Fatal(err)
		}
		resolve(a, pump, "SE")
		resolve(a, office, "")
	}
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "UPDATE geocoded_positions SET country = NULL WHERE lat_e4 = $1", pump.LatE4); err != nil { // as an earlier version kept it
		t.Fatal(err)
	}

	ask := func(want map[core.GeoCell]string, waiting ...core.GeoCell) {
		t.Helper()
		got, still, err := s.AddressCountries(ctx, account, cells)
		if err != nil {
			t.Fatal(err)
		}
		countries := map[core.GeoCell]string{}
		for c, a := range got {
			countries[c] = a.Country
		}
		slices.SortFunc(still, func(a, b core.GeoCell) int { return cmp.Compare(a.LatE4, b.LatE4) })
		if !maps.Equal(countries, want) || !slices.Equal(still, waiting) {
			t.Errorf("countries %v, waiting for %v; want %v, %v", countries, still, want, waiting)
		}
	}
	// The pump's address stays while its country is asked for.
	ask(map[core.GeoCell]string{pump: "", office: ""}, sea, pump)
	ask(map[core.GeoCell]string{pump: "", office: ""}, sea, pump)
	claimed := map[core.GeoCell]int{}
	for at := t0; ; at = at.Add(time.Hour) {
		c, ok, err := s.ClaimGeocoding(ctx, at, time.Minute, geocode.DefaultParams().MaxAttempts)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		if c.AccountID == account {
			claimed[c.Cell]++
		}
	}
	if n := geocode.DefaultParams().MaxAttempts; claimed[pump] != n || claimed[sea] != n || claimed[office] != 0 {
		t.Errorf("claims %v", claimed)
	}
	ask(map[core.GeoCell]string{pump: "", office: ""}) // given up on, its address still there
	claimedAgo := func(age time.Duration) {
		t.Helper()
		if _, err := conn.Exec(ctx, "UPDATE geocoded_positions SET claimed_at = now() - $1::interval WHERE lat_e4 = $2", age, sea.LatE4); err != nil {
			t.Fatal(err)
		}
	}
	claimedAgo(0) // its last attempt under way: it may still answer
	ask(map[core.GeoCell]string{pump: "", office: ""}, sea)
	claimedAgo(geocode.DefaultParams().Lease + time.Minute)
	ask(map[core.GeoCell]string{pump: "", office: ""})
	resolve(account, pump, "SE")
	ask(map[core.GeoCell]string{pump: "SE", office: ""})
	if got, err := s.Addresses(ctx, other, cells); err != nil || len(got) != 2 {
		t.Errorf("another account's: %v, %v", got, err)
	}
}
