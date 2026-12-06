package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"runsten/internal/core"
)

// fakeReleases is a Releases: a read at checkedAt, with a newer release, or none.
type fakeReleases struct {
	checkedAt time.Time
	update    Release
	ok        bool
}

func (f fakeReleases) Latest() (time.Time, Release, bool) { return f.checkedAt, f.update, f.ok }

// TestInstanceJSON: the release running, without a check, with one and nothing newer,
// and with a newer release out; the map tiles, none then raster or vector ones; the
// geocoder's credit.
func TestInstanceJSON(t *testing.T) {
	e, c := readerEnv(t)
	u := e.api.URL + "/api/v1/instance"
	e.server.Version = "0.11.0"

	if _, body := get(t, noFollow(), u, c); body != `{"version":"0.11.0","update_check":false,"checked_at":null,"update":null,"notifications":false,"map_tiles":null,"geocoder_credit":null}`+"\n" {
		t.Errorf("no check: %s", body)
	}
	e.server.Releases = fakeReleases{}
	if _, body := get(t, noFollow(), u, c); body != `{"version":"0.11.0","update_check":true,"checked_at":null,"update":null,"notifications":false,"map_tiles":null,"geocoder_credit":null}`+"\n" {
		t.Errorf("not read yet: %s", body)
	}
	read := time.Date(2026, 10, 26, 11, 0, 0, 0, time.FixedZone("CET", 3600))
	e.server.Releases = fakeReleases{checkedAt: read}
	_, body := get(t, noFollow(), u, c)
	golden(t, "instance.json", body)
	e.server.Releases = fakeReleases{
		checkedAt: read,
		update:    Release{Version: "0.12.0", URL: "https://github.com/runsten-app/runsten/releases/tag/v0.12.0"}, ok: true,
	}
	resp, body := get(t, noFollow(), u, c)
	if resp.status != http.StatusOK {
		t.Fatalf("status %d: %s", resp.status, body)
	}
	golden(t, "instance-update.json", body)

	e.server.Map = &MapTiles{URL: "https://tile.openstreetmap.org/{z}/{x}/{y}.png", Attribution: "© OpenStreetMap contributors"}
	_, body = get(t, noFollow(), u, c)
	golden(t, "instance-maps.json", body)
	e.server.Map = &MapTiles{URL: "https://maps.example/europe.pmtiles", Attribution: "© Someone"}
	if _, body := get(t, noFollow(), u, c); !strings.HasSuffix(body, `"map_tiles":{"url":"https://maps.example/europe.pmtiles","attribution":"© Someone"},"geocoder_credit":null}`+"\n") {
		t.Errorf("vector tiles: %s", body)
	}
	// The geocoder's own credit, for a client to show with the addresses' sources.
	e.server.GeocoderCredit = &core.Credit{Text: "Powered by Geoapify", URL: "https://www.geoapify.com/"}
	if _, body := get(t, noFollow(), u, c); !strings.HasSuffix(body, `"geocoder_credit":{"text":"Powered by Geoapify","url":"https://www.geoapify.com/"}}`+"\n") {
		t.Errorf("geocoder credit: %s", body)
	}

	resp, body = get(t, noFollow(), u)
	if resp.status != http.StatusUnauthorized {
		t.Errorf("without a session: %d", resp.status)
	}
	wantError(t, body, "unauthorized")
}
