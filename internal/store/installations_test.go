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

func TestInstallationPowerAndNames(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, v := newVehicle(t, s, "driver", "WBA00000000000001")
	b, _ := newVehicle(t, s, "another", "WBA00000000000002")
	place, err := s.CreatePlace(ctx, a, home(t))
	if err != nil {
		t.Fatal(err)
	}
	code, err := s.ChangeInstallation(ctx, a, api.InstallationChange{Action: "create", Place: place, Name: "Garage", Source: "ha"})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(code, ".")
	id := parts[1]
	if err := s.PairInstallation(ctx, a, "grant:one", "ha", id, place, parts[2]); err != nil {
		t.Fatal(err)
	}
	change := func(action string) {
		t.Helper()
		if code, err := s.ChangeInstallation(ctx, a, api.InstallationChange{Action: action, ID: id, Name: "Garage 2"}); err != nil || code != "" {
			t.Fatal(code, err)
		}
	}
	change("rename")
	if rows, err := s.Installations(ctx, a); err != nil || len(rows) != 1 || rows[0].Name != "Garage 2" || rows[0].Received || rows[0].Status != "paired" {
		t.Fatal(rows, err)
	}
	save := func(writer string, n int) error {
		return s.inAccount(ctx, a, func(tx pgx.Tx) error {
			var split *api.LiveSupply
			if n == 3 {
				split = &api.LiveSupply{At: t0, SolarW: 2}
			}
			return savePower(ctx, tx, a, v, t0, api.PowerReport{Source: "ha", Instance: id, Place: place, ChargerPower: api.ChargerPower{At: t0.Add(time.Duration(n) * time.Second), Watts: float64(n), Supply: split}}, writer)
		})
	}
	if !errors.Is(save("grant:other", 1), api.ErrNotFound) {
		t.Fatal("unpaired writer")
	}
	if err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
		return savePower(ctx, tx, a, v, t0, api.PowerReport{Source: "ha", Instance: id, Place: id}, "grant:one")
	}); !errors.Is(err, api.ErrChargeElsewhere) {
		t.Fatal("valid pairing at another place", err)
	}
	for _, n := range []int{1, 3, 2} {
		if err := save("grant:one", n); err != nil {
			t.Fatal(err)
		}
	}
	if p, err := s.ChargerPower(ctx, a, v, place, t0); err != nil || p == nil || p.Watts != 3 || p.Supply == nil || p.Supply.SolarW != 2 || !p.Supply.At.Equal(t0) {
		t.Fatal(p, err)
	}
	if p, err := s.ChargerPower(ctx, a, v, id, t0); err != nil || p != nil {
		t.Fatal("wrong place", p, err)
	}
	if p, err := s.ChargerPower(ctx, b, v, place, t0); err != nil || p != nil {
		t.Fatal(p, err)
	}
	if p, err := s.ChargerPower(ctx, a, v, place, t0.Add(time.Hour)); err != nil || p != nil {
		t.Fatal(p, err)
	}
	m := core.ChargingMeasurement{MeasurementKey: core.MeasurementKey{Source: "ha", Instance: id, ExternalKey: "42"}, Charger: id, PlaceID: place, Start: t0, End: t0.Add(time.Hour), Coverage: "complete", Method: "session", ResolutionKWh: 0.1, KWh: 22}
	if err := s.PutMeasurement(ctx, a, m); err != nil {
		t.Fatal(err)
	}
	if err := s.readInAccount(ctx, a, func(tx pgx.Tx) error {
		ms, err := readMeasurements(ctx, tx, "instance=$1", id)
		if err == nil && (len(ms) != 1 || ms[0].InstallationName != "Garage 2") {
			t.Errorf("name: %+v", ms)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMeasurement(ctx, a, m.MeasurementKey); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.Installations(ctx, a); err != nil || len(rows) != 1 || !rows[0].Received {
		t.Fatal(rows, err)
	}
	if err := save("grant:one", 4); err != nil {
		t.Fatal(err)
	}
	if p, err := s.ChargerPower(ctx, a, v, place, t0); err != nil || p == nil || p.Supply != nil {
		t.Fatal(p, err)
	}
	change("revoke")
	if p, err := s.ChargerPower(ctx, a, v, place, t0); err != nil || p != nil {
		t.Fatal(p, err)
	}
	if !errors.Is(save("grant:one", 4), api.ErrNotFound) {
		t.Fatal("revoked writer")
	}
	change("remove")
	if rows, err := s.Installations(ctx, a); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestPowerHandoffAndWriterChange(t *testing.T) {
	s, _ := testStore(t)
	ctx := t.Context()
	a, v := newVehicle(t, s, "driver", "WBA00000000000001")
	place, err := s.CreatePlace(ctx, a, home(t))
	if err != nil {
		t.Fatal(err)
	}
	pair := func(writer string) string {
		t.Helper()
		code, err := s.ChangeInstallation(ctx, a, api.InstallationChange{Action: "create", Place: place, Name: writer, Source: "ha"})
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(code, ".")
		if err := s.PairInstallation(ctx, a, writer, "ha", parts[1], place, parts[2]); err != nil {
			t.Fatal(err)
		}
		return parts[1]
	}
	first, second := pair("grant:one"), pair("grant:two")
	report := func(id, writer string, seconds int, want float64) {
		t.Helper()
		err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
			return savePower(ctx, tx, a, v, t0, api.PowerReport{Source: "ha", Instance: id, Place: place, ChargerPower: api.ChargerPower{At: t0.Add(time.Duration(seconds) * time.Second), Watts: float64(seconds)}}, writer)
		})
		if err != nil {
			t.Fatal(err)
		}
		if p, err := s.ChargerPower(ctx, a, v, place, t0); err != nil || p == nil || p.Watts != want {
			t.Fatal(p, err)
		}
	}
	report(first, "grant:one", 1, 1)
	report(second, "grant:two", 90, 1)
	report(second, "grant:two", 91, 91)
	// An older API changes the binding without knowing about charger_power.
	if err := s.inAccount(ctx, a, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE charger_installations SET writer='grant:replacement' WHERE id=$1`, second)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if p, err := s.ChargerPower(ctx, a, v, place, t0); err != nil || p != nil {
		t.Fatal(p, err)
	}
}
