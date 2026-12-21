package store

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"runsten/internal/api"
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
	denied(s.PairInstallation(ctx, b, "other", "ha", one[1], place, one[2]))
	denied(s.PairInstallation(ctx, a, "other", "other", one[1], place, one[2]))
	denied(s.PairInstallation(ctx, a, "other", "ha", one[1], two[1], one[2]))
	denied(pair("other", []string{place, one[1], two[2]}))
	results := make(chan error, 2)
	for _, w := range []string{"writer1", "writer2"} {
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
	denied(pair("third", one))
	renewed := issue("rotate", one[1])
	if renewed[1] != one[1] {
		t.Fatal("rotation changed installation")
	}
	denied(pair("third", one))
	if err := pair("grant:test", renewed); err != nil {
		t.Fatal(err)
	}
	denied(pair("grant:test", two))
	if err := pair("second", two); err != nil {
		t.Fatal(err)
	}
	check := func(writer, source, id, location string) error {
		return s.inAccount(ctx, a, func(tx pgx.Tx) error {
			return requireInstallation(ctx, tx, writer, source, id, location)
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
	denied(pair("new", stale))
}
