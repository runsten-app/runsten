package store

import (
	"os"
	"path"
	"slices"
	"strings"
	"testing"
)

// The embedded migrations are the directory's, every one, in file name order.
func TestMigrations(t *testing.T) {
	entries, err := os.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			want = append(want, path.Join("migrations", e.Name()))
		}
	}
	got, err := Migrations()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || !slices.Equal(got, want) {
		t.Fatalf("Migrations() = %v, want the directory's %v", got, want)
	}
	if !slices.IsSorted(got) {
		t.Errorf("Migrations() not in file name order: %v", got)
	}
}
