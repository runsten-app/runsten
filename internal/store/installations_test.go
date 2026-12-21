package store

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
	"runsten/internal/auth"
	"runsten/internal/core"
)

func TestInstallationBindings(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, _ := newVehicle(t, s, "a", "WBA00000000000001")
	b, _ := newVehicle(t, s, "b", "WBA00000000000002")
	place, err := s.CreatePlace(ctx, a, home(t))
	if err != nil {
		t.Fatal(err)
	}
	issue := func(action, id string) []string {
		t.Helper()
		code, err := s.ChangeInstallation(ctx, a, api.InstallationChange{Action: action, ID: id, Place: place, Name: "Garage", Source: "ha"})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(code, ".")
	}
	denied := func(err error) {
		t.Helper()
		if !errors.Is(err, api.ErrNotFound) {
			t.Fatalf("expected hidden binding, got %v", err)
		}
	}
	one, two := issue("create", ""), issue("create", "")
	pair := func(writer string, code []string) error {
		return s.PairInstallation(ctx, a, writer, "ha", code[1], place, code[2])
	}
	denied(s.PairInstallation(ctx, b, "grant:other", "ha", one[1], place, one[2]))
	denied(s.PairInstallation(ctx, a, "grant:other", "other", one[1], place, one[2]))
	denied(s.PairInstallation(ctx, a, "grant:other", "ha", one[1], two[1], one[2]))
	denied(pair("grant:other", []string{place, one[1], two[2]}))
	results := make(chan error, 2)
	for _, w := range []string{"grant:writer1", "grant:writer2"} {
		go func() { results <- pair(w, one) }()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil {
		t.Fatal(first)
	}
	denied(second)
	denied(pair("grant:third", one))
	renewed := issue("rotate", one[1])
	if renewed[1] != one[1] {
		t.Fatal("rotation changed installation")
	}
	denied(pair("grant:third", one))
	if err := pair("grant:test", renewed); err != nil {
		t.Fatal(err)
	}
	// A lost response can lead to a replay. The code is consumed, but
	// the original writer can still submit its session below.
	denied(pair("grant:test", renewed))
	denied(pair("grant:test", two))
	if err := pair("grant:second", two); err != nil {
		t.Fatal(err)
	}
	check := func(writer, source, id, location string) error {
		return s.inAccount(ctx, a, func(tx pgx.Tx) error {
			return lockMeasurement(ctx, tx, a, writer, core.MeasurementKey{Source: source, Instance: id, ExternalKey: "session"}, location)
		})
	}
	if err := check("grant:test", "ha", one[1], place); err != nil {
		t.Fatal(err)
	}
	denied(check("grant:test", "ha", two[1], place))
	denied(check("grant:test", "other", one[1], place))
	denied(check("grant:test", "ha", one[1], two[1]))
	denied(check("grant:test", "ha", two[1], ""))
	denied(check("grant:test", "", "", two[1]))
	other := home(t)
	other.Name = "Work"
	other.Position.Lat++
	other.WithoutPosition = false
	elsewhere, err := s.CreatePlace(ctx, a, other)
	if err != nil {
		t.Fatal(err)
	}
	m := core.ChargingMeasurement{MeasurementKey: core.MeasurementKey{Source: "ha", Instance: one[1], ExternalKey: "session"}, PlaceID: elsewhere, Charger: "Garage", Start: t0, End: t0.Add(time.Hour), KWh: 12, ResolutionKWh: 0.1, Coverage: "complete", Method: "session"}
	if err := s.PutMeasurement(ctx, a, m); err != nil {
		t.Fatal(err)
	}
	denied(check("grant:test", "ha", one[1], place))
	denied(check("grant:test", "ha", one[1], ""))
	if err := s.DeleteMeasurement(ctx, a, m.MeasurementKey); err != nil {
		t.Fatal(err)
	}
	if err := check("grant:test", "ha", one[1], ""); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := s.ExportAccount(ctx, a, t0, nil, &out); err != nil {
		t.Fatal(err)
	}
	for _, str := range []string{"grant:test", "pairing_hash", one[2]} {
		if strings.Contains(out.String(), str) {
			t.Fatal("export leaked binding")
		}
	}
	issue("revoke", one[1])
	denied(check("grant:test", "ha", one[1], place))
	rows, err := s.Installations(ctx, a)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	if rows, err := s.Installations(ctx, b); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	stale := issue("rotate", one[1])
	if err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE charger_installations SET expires_at=now()-interval '1 minute' WHERE id=$1", one[1])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	denied(pair("grant:new", stale))
	user, err := s.CreateUser(ctx, a, "alice", "hash")
	if err != nil {
		t.Fatal(err)
	}
	token := func(n byte) string {
		t.Helper()
		id, err := s.CreateToken(ctx, auth.Token{AccountID: a, UserID: user, Name: "Garage", CreatedAt: t0, Scopes: []auth.Scope{auth.ScopeMeasurements}}, bytes.Repeat([]byte{n}, 32))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	remove := func(id string) {
		t.Helper()
		if ok, err := s.DeleteToken(ctx, a, user, id); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	fresh := issue("rotate", one[1])
	retired := token(1)
	remove(retired)
	denied(pair(retired, fresh))
	live := token(2)
	if err := pair(live, fresh); err != nil {
		t.Fatal(err)
	}
	// An older API can remove a token without clearing the installation.
	status := func(want string) {
		t.Helper()
		rows, err := s.Installations(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.ID == one[1] && row.Status == want {
				return
			}
		}
		t.Fatalf("want %s for first installation, got %+v", want, rows)
	}
	status("paired")
	if err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM api_tokens WHERE id::text=$1", live)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	status("inactive")
	live = token(3)
	if err := pair(live, issue("rotate", one[1])); err != nil {
		t.Fatal(err)
	}
	status("paired")
	remove(live)
	status("inactive")
	denied(check(live, "ha", one[1], place))
}
