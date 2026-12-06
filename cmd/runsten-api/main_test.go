package main

import (
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"runsten/internal/api"
	"runsten/internal/archive"
	"runsten/internal/bmw"
	"runsten/internal/flags"
	"runsten/internal/geocode/geoapify"
	"runsten/internal/geocode/nominatim"
	"runsten/internal/geocode/opencage"
	"runsten/internal/platform/health"
	"runsten/internal/platform/maptiles"
	"runsten/internal/polestar"
	"runsten/internal/polestarid"
	"runsten/internal/volvo"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func base() map[string]string {
	return map[string]string{
		"RUNSTEN_DATABASE_URL": "postgres://x", "RUNSTEN_TOKEN_KEY": "k", "RUNSTEN_VOLVO_API_KEY": "a",
		"RUNSTEN_VOLVO_CLIENT_ID": "id", "RUNSTEN_VOLVO_CLIENT_SECRET": "secret",
		"RUNSTEN_VOLVO_REDIRECT_URI": "https://runsten.example/auth/volvo/callback",
	}
}

// TestLoadConfigVolvoID checks that the Volvo ID follows the application's client ID,
// unless RUNSTEN_VOLVO_AUTH_URL names one.
func TestLoadConfigVolvoID(t *testing.T) {
	for _, tc := range []struct{ clientID, authURL, want string }{
		{"dc-abc", "", volvo.DefaultAuthURL},
		{"vid-dc-abc", "", volvo.KeycloakAuthURL},
		{"vid-dc-abc", "http://sim:8080", "http://sim:8080"},
	} {
		m := base()
		m["RUNSTEN_VOLVO_CLIENT_ID"], m["RUNSTEN_VOLVO_AUTH_URL"] = tc.clientID, tc.authURL
		cfg, err := loadConfig(env(m))
		if err != nil || cfg.app.BaseURL != tc.want {
			t.Errorf("%s, %q: auth URL = %q (%v), want %q", tc.clientID, tc.authURL, cfg.app.BaseURL, err, tc.want)
		}
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := loadConfig(env(base()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.addr != "127.0.0.1:8081" || cfg.baseURL != volvo.DefaultBaseURL || cfg.app.BaseURL != volvo.DefaultAuthURL ||
		cfg.aximoteURL != "https://api.aximote.com" || cfg.polestarURL != polestar.DefaultBaseURL ||
		cfg.polestarID != (polestarid.Hosts{Auth: polestarid.DefaultAuthURL, API: polestarid.DefaultAPIURL}) ||
		!slices.Equal(cfg.app.Scopes, volvo.DefaultScopes()) || cfg.app.ClientID != "id" || cfg.app.ClientSecret != "secret" ||
		cfg.logLevel != slog.LevelInfo || cfg.geocoder != nil || cfg.geocode.Interval != time.Second || !cfg.privateDestinations ||
		cfg.appURL != "" || !cfg.secureCookies || cfg.updateCheck || len(cfg.flags) != 0 || cfg.unknownFlags != nil ||
		cfg.mapTiles != nil || mapTilesOf(cfg.mapTiles) != nil {
		t.Errorf("config = %+v", cfg)
	}
}

// The reverse geocoder speaks Nominatim's API by default, OpenCage's or Geoapify's when
// told; those need their key in the URL, never told back in an error nor to the accounts,
// which are told its API's name and its host.
func TestLoadConfigGeocoder(t *testing.T) {
	for _, tt := range []struct {
		name, api, url string
		want           any // the geocoder's type; nil: none
		info           api.Geocoder
		err            string
	}{
		{"none", "", "", nil, api.Geocoder{}, ""},
		{"nominatim by default", "", "https://nominatim.example", &nominatim.Client{}, api.Geocoder{Name: "Nominatim", Host: "nominatim.example"}, ""},
		{"nominatim", "nominatim", "https://nominatim.example:8080/", &nominatim.Client{}, api.Geocoder{Name: "Nominatim", Host: "nominatim.example"}, ""},
		{"opencage", "opencage", "https://api.opencagedata.com?key=oc-key", &opencage.Client{}, api.Geocoder{Name: "OpenCage", Host: "api.opencagedata.com"}, ""},
		{"opencage without a URL", "opencage", "", nil, api.Geocoder{}, "RUNSTEN_GEOCODER_URL"},
		{"opencage without a key", "opencage", "https://api.opencagedata.com", nil, api.Geocoder{}, "RUNSTEN_GEOCODER_URL"},
		{"geoapify", "geoapify", "https://api.geoapify.com?apiKey=geo-key", &geoapify.Client{}, api.Geocoder{Name: "Geoapify", Host: "api.geoapify.com"}, ""},
		{"geoapify without a URL", "geoapify", "", nil, api.Geocoder{}, "RUNSTEN_GEOCODER_URL"},
		{"geoapify without a key", "geoapify", "https://api.geoapify.com", nil, api.Geocoder{}, "RUNSTEN_GEOCODER_URL"},
		{"another API", "google", "https://maps.example?key=oc-key", nil, api.Geocoder{}, "RUNSTEN_GEOCODER_API"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := base()
			m["RUNSTEN_GEOCODER_API"], m["RUNSTEN_GEOCODER_URL"] = tt.api, tt.url
			cfg, err := loadConfig(env(m))
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) || strings.Contains(err.Error(), "oc-key") {
					t.Errorf("error %v, want one about %s, without the key", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprintf("%T", cfg.geocoder) != fmt.Sprintf("%T", tt.want) {
				t.Errorf("geocoder %T, want %T", cfg.geocoder, tt.want)
			}
			if cfg.geocoderInfo != tt.info {
				t.Errorf("geocoder told %+v, want %+v", cfg.geocoderInfo, tt.info)
			}
		})
	}
}

// The export archives go to a directory, the system's temporary one by default, or to
// a bucket, whose endpoint and name go together.
func TestLoadConfigExports(t *testing.T) {
	cfg, err := loadConfig(env(base()))
	if err != nil || cfg.exportDir != filepath.Join(os.TempDir(), "runsten-exports") || cfg.exportS3.Bucket != "" {
		t.Fatalf("default: %q, %+v, %v", cfg.exportDir, cfg.exportS3, err)
	}
	m := base()
	m["RUNSTEN_EXPORT_DIR"] = "/var/lib/runsten/exports"
	m["RUNSTEN_EXPORT_S3_ENDPOINT"], m["RUNSTEN_EXPORT_S3_BUCKET"] = "https://s3.fr-par.scw.cloud", "runsten-exports"
	m["RUNSTEN_EXPORT_S3_REGION"], m["RUNSTEN_EXPORT_S3_ACCESS_KEY"], m["RUNSTEN_EXPORT_S3_SECRET_KEY"] = "fr-par", "key", "secret"
	cfg, err = loadConfig(env(m))
	want := archive.S3Config{Endpoint: "https://s3.fr-par.scw.cloud", Bucket: "runsten-exports", Region: "fr-par", AccessKey: "key", SecretKey: "secret"}
	if err != nil || cfg.exportDir != "/var/lib/runsten/exports" || cfg.exportS3 != want {
		t.Fatalf("set: %q, %+v, %v", cfg.exportDir, cfg.exportS3, err)
	}
	if a, err := exportArchives(cfg); err != nil || a == nil {
		t.Errorf("the bucket: %v", err)
	}
	delete(m, "RUNSTEN_EXPORT_S3_ENDPOINT")
	if _, err := loadConfig(env(m)); err == nil || !strings.Contains(err.Error(), "RUNSTEN_EXPORT_S3_BUCKET") {
		t.Errorf("a bucket without its endpoint: %v", err)
	}
	cfg.exportS3, cfg.exportDir = archive.S3Config{}, t.TempDir()
	if a, err := exportArchives(cfg); err != nil || a == nil {
		t.Errorf("the directory: %v", err)
	}
}

func TestLoadConfigOverrides(t *testing.T) {
	m := base()
	for k, v := range map[string]string{
		"RUNSTEN_VOLVO_BASE_URL": "http://localhost:8080", "RUNSTEN_VOLVO_AUTH_URL": "http://localhost:8080",
		"RUNSTEN_VOLVO_SCOPES": "openid  conve:odometer_status", "RUNSTEN_API_ADDR": ":9000", "RUNSTEN_LOG_LEVEL": "debug",
		"RUNSTEN_VOLVO_REDIRECT_URI": "http://127.0.0.1:8081/auth/volvo/callback", "RUNSTEN_ACCESS_RESTRICTED": "true",
		"RUNSTEN_APP_URL": "http://127.0.0.1:5173", "RUNSTEN_GEOCODER_URL": "https://nominatim.example",
		"RUNSTEN_GEOCODER_INTERVAL": "2s", "RUNSTEN_HEALTH_TOKEN": strings.Repeat("h", minHealthToken),
		"RUNSTEN_PRIVATE_DESTINATIONS": "false", "RUNSTEN_AXIMOTE_BASE_URL": "http://localhost:8080",
		"RUNSTEN_POLESTAR_BASE_URL": "http://localhost:8080/eu-north-1/data-portal/m2m", "RUNSTEN_UPDATE_CHECK": "true",
		"RUNSTEN_FLAGS": "source.tesla=false, removed.flag=true", "RUNSTEN_POLESTAR_ID_AUTH_URL": "http://localhost:8080/polestar-id",
		"RUNSTEN_POLESTAR_ID_API_URL": "http://localhost:8080/polestar-id/eu-north-1/mystar-v2",
		"RUNSTEN_BMW_AUTH_URL":        "http://localhost:8080/gcdm/oauth", "RUNSTEN_BMW_API_URL": "http://localhost:8080",
		"RUNSTEN_TESLAMATE_IMPORTS": "1", "RUNSTEN_WEB_MAP_TILES": "https://maps.example/europe.pmtiles",
	} {
		m[k] = v
	}
	cfg, err := loadConfig(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.baseURL != "http://localhost:8080" || cfg.app.BaseURL != "http://localhost:8080" || cfg.addr != ":9000" || !cfg.restricted ||
		!slices.Equal(cfg.app.Scopes, []string{"openid", "conve:odometer_status"}) || cfg.logLevel != slog.LevelDebug ||
		cfg.appURL != "http://127.0.0.1:5173/" || cfg.geocoder == nil || cfg.geocode.Interval != 2*time.Second ||
		cfg.healthToken != strings.Repeat("h", minHealthToken) || cfg.privateDestinations || cfg.aximoteURL != "http://localhost:8080" ||
		cfg.polestarURL != "http://localhost:8080/eu-north-1/data-portal/m2m" || cfg.secureCookies ||
		cfg.app.RedirectURI != "http://127.0.0.1:8081/auth/volvo/callback" || !cfg.updateCheck || cfg.teslaMateImports != 1 ||
		!maps.Equal(cfg.flags, map[flags.Name]bool{flags.SourceTesla: false}) || !slices.Equal(cfg.unknownFlags, []string{"removed.flag"}) ||
		cfg.polestarID != (polestarid.Hosts{Auth: "http://localhost:8080/polestar-id", API: "http://localhost:8080/polestar-id/eu-north-1/mystar-v2"}) ||
		cfg.bmw != (bmw.Hosts{Auth: "http://localhost:8080/gcdm/oauth", API: "http://localhost:8080"}) ||
		cfg.mapTiles == nil || *cfg.mapTiles != (maptiles.Tiles{URL: "https://maps.example/europe.pmtiles", Attribution: maptiles.DefaultAttribution}) {
		t.Errorf("config = %+v", cfg)
	}
	if m := mapTilesOf(cfg.mapTiles); m == nil || *m != (api.MapTiles{URL: "https://maps.example/europe.pmtiles", Attribution: maptiles.DefaultAttribution}) {
		t.Errorf("the API's tiles: %+v", m)
	}
}

// TestLoadConfigWithoutAPIKey: the instance's key is optional; without it, every account
// gives its own.
func TestLoadConfigWithoutAPIKey(t *testing.T) {
	m := base()
	delete(m, "RUNSTEN_VOLVO_API_KEY")
	if cfg, err := loadConfig(env(m)); err != nil || cfg.apiKey != "" {
		t.Errorf("without the instance's key: %+v, %v", cfg, err)
	}
}

// TestLoadConfigWithoutVolvo: an instance without a Volvo application needs only the
// address it is opened at.
func TestLoadConfigWithoutVolvo(t *testing.T) {
	cfg, err := loadConfig(env(map[string]string{
		"RUNSTEN_DATABASE_URL": "postgres://x", "RUNSTEN_TOKEN_KEY": "k", "RUNSTEN_APP_URL": "https://runsten.example",
	}))
	if err != nil || cfg.app.ClientID != "" || cfg.app.RedirectURI != "" || cfg.appURL != "https://runsten.example/" || !cfg.secureCookies {
		t.Errorf("without Volvo: %+v, %v", cfg, err)
	}
	// An instance set up with the redirect URI alone, before RUNSTEN_APP_URL, still starts.
	cfg, err = loadConfig(env(map[string]string{
		"RUNSTEN_DATABASE_URL": "postgres://x", "RUNSTEN_TOKEN_KEY": "k",
		"RUNSTEN_VOLVO_REDIRECT_URI": "https://runsten.example/auth/volvo/callback",
	}))
	if err != nil || cfg.app.ClientID != "" || !cfg.secureCookies {
		t.Errorf("without Volvo, with the redirect URI: %+v, %v", cfg, err)
	}
}

// TestLoadConfigRedirectFromAppURL: the redirect URI defaults to RUNSTEN_APP_URL's
// callback route, prefix included, and is checked as a given one.
func TestLoadConfigRedirectFromAppURL(t *testing.T) {
	m := base()
	delete(m, "RUNSTEN_VOLVO_REDIRECT_URI")
	m["RUNSTEN_APP_URL"] = "https://example.org/runsten"
	cfg, err := loadConfig(env(m))
	if err != nil || cfg.app.RedirectURI != "https://example.org/runsten/auth/volvo/callback" || !cfg.secureCookies {
		t.Errorf("redirect URI from RUNSTEN_APP_URL: %+v, %v", cfg, err)
	}
	m["RUNSTEN_APP_URL"] = "http://192.168.1.20:8082"
	if _, err := loadConfig(env(m)); err == nil || !strings.Contains(err.Error(), "RUNSTEN_APP_URL") {
		t.Errorf("http on the network: %v", err)
	}
	// Given, the redirect URI wins: development, where Vite serves the interface.
	m["RUNSTEN_APP_URL"] = "http://127.0.0.1:5173"
	m["RUNSTEN_VOLVO_REDIRECT_URI"] = "http://127.0.0.1:8081/auth/volvo/callback"
	if cfg, err := loadConfig(env(m)); err != nil || cfg.app.RedirectURI != m["RUNSTEN_VOLVO_REDIRECT_URI"] || cfg.secureCookies {
		t.Errorf("given redirect URI: %+v, %v", cfg, err)
	}
}

func TestLoadConfigVolvoErrors(t *testing.T) {
	for name, tt := range map[string]struct {
		set, unset []string
		want       string
	}{
		"no address":         {unset: []string{"RUNSTEN_VOLVO_REDIRECT_URI"}, want: "RUNSTEN_APP_URL is required"},
		"client ID alone":    {unset: []string{"RUNSTEN_VOLVO_CLIENT_SECRET"}, want: "go together"},
		"secret alone":       {unset: []string{"RUNSTEN_VOLVO_CLIENT_ID"}, want: "go together"},
		"key without client": {unset: []string{"RUNSTEN_VOLVO_CLIENT_ID", "RUNSTEN_VOLVO_CLIENT_SECRET"}, want: "RUNSTEN_VOLVO_API_KEY needs"},
		"redirect over http": {set: []string{"RUNSTEN_VOLVO_REDIRECT_URI", "http://nas.local/auth/volvo/callback"}, want: "RUNSTEN_VOLVO_REDIRECT_URI"},
		// The session cookie would not be Secure, and would cross the network in clear text.
		"address over http": {set: []string{"RUNSTEN_APP_URL", "http://nas.local:8082"}, want: "http is only accepted on a loopback host"},
	} {
		m := base()
		for _, k := range tt.unset {
			delete(m, k)
		}
		for i := 0; i+1 < len(tt.set); i += 2 {
			m[tt.set[i]] = tt.set[i+1]
		}
		if _, err := loadConfig(env(m)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLoadConfigErrors(t *testing.T) {
	_, err := loadConfig(env(map[string]string{
		"RUNSTEN_VOLVO_AUTH_URL": "volvoid", "RUNSTEN_VOLVO_SCOPES": "openid conve:unlock", "RUNSTEN_LOG_LEVEL": "loud",
		"RUNSTEN_ACCESS_RESTRICTED": "maybe", "RUNSTEN_APP_URL": "/connection",
		"RUNSTEN_GEOCODER_URL": "nominatim", "RUNSTEN_GEOCODER_INTERVAL": "10ms", "RUNSTEN_HEALTH_TOKEN": "short",
		"RUNSTEN_PRIVATE_DESTINATIONS": "sometimes", "RUNSTEN_AXIMOTE_BASE_URL": "aximote", "RUNSTEN_POLESTAR_BASE_URL": "polestar",
		"RUNSTEN_UPDATE_CHECK": "daily", "RUNSTEN_FLAGS": "source.tesla", "RUNSTEN_TESLAMATE_IMPORTS": "0",
		"RUNSTEN_WEB_MAP_TILES": "https://tiles.example/{x}/{y}.png",
	}))
	if err == nil {
		t.Fatal("error expected")
	}
	for _, want := range []string{
		"RUNSTEN_DATABASE_URL", "RUNSTEN_TOKEN_KEY", "RUNSTEN_VOLVO_AUTH_URL", "conve:unlock", "RUNSTEN_LOG_LEVEL",
		"RUNSTEN_ACCESS_RESTRICTED", "RUNSTEN_APP_URL", "RUNSTEN_GEOCODER_URL", "RUNSTEN_GEOCODER_INTERVAL",
		"RUNSTEN_HEALTH_TOKEN", "RUNSTEN_PRIVATE_DESTINATIONS", "RUNSTEN_AXIMOTE_BASE_URL", "RUNSTEN_POLESTAR_BASE_URL",
		"RUNSTEN_UPDATE_CHECK", "RUNSTEN_FLAGS", "RUNSTEN_TESLAMATE_IMPORTS", "RUNSTEN_WEB_MAP_TILES",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error should mention %s: %v", want, err)
		}
	}
}

func TestValidateRedirectURI(t *testing.T) {
	for uri, ok := range map[string]bool{
		"https://runsten.example/auth/volvo/callback":         true,
		"https://example.org/runsten/auth/volvo/callback":     true, // behind a prefix
		"http://localhost:8081/auth/volvo/callback":           true,
		"http://127.0.0.1:8081/auth/volvo/callback":           true,
		"http://[::1]:8081/auth/volvo/callback":               true,
		"http://nas.local:8081/auth/volvo/callback":           false, // code in clear text on the network
		"https://runsten.example/callback":                    false,
		"https://runsten.example/auth/volvo/callback?next=/x": false,
		"https://runsten.example/auth/volvo/callback#x":       false,
		"https://user:pw@runsten.example/auth/volvo/callback": false,
		"ftp://runsten.example/auth/volvo/callback":           false,
		"/auth/volvo/callback":                                false,
		"://":                                                 false,
	} {
		if err := validateRedirectURI(uri); (err == nil) != ok {
			t.Errorf("%s: %v", uri, err)
		}
	}
}

func TestSiteURL(t *testing.T) {
	for redirect, want := range map[string]string{
		"https://runsten.example/auth/volvo/callback":     "https://runsten.example/auth/volvo/start",
		"https://example.org/runsten/auth/volvo/callback": "https://example.org/runsten/auth/volvo/start",
	} {
		u, _ := url.Parse(redirect)
		if got := siteURL(u, "/auth/volvo/start"); got != want {
			t.Errorf("siteURL(%s) = %s", redirect, got)
		}
	}
}

func TestReadPassword(t *testing.T) {
	for _, tt := range []struct {
		in, want string
		ok       bool
	}{
		{"correct horse battery staple\n", "correct horse battery staple", true},
		{"with CRLF line end\r\nsecond line\n", "with CRLF line end", true},
		{"no newline", "no newline", true},
		{"", "", false},
	} {
		got, err := readPassword(strings.NewReader(tt.in))
		if got != tt.want || (err == nil) != tt.ok {
			t.Errorf("readPassword(%q) = %q, %v", tt.in, got, err)
		}
	}
}

// pipe returns a file whose content is s, as a non-terminal stdin.
func pipe(t *testing.T, s string) *os.File {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	return f
}

// TestUserCommandErrors: what is refused before any database access.
func TestUserCommandErrors(t *testing.T) {
	db := env(map[string]string{"RUNSTEN_DATABASE_URL": "postgres://127.0.0.1:1/none?connect_timeout=1"})
	for _, tt := range []struct {
		name, user, stdin, want string
		getenv                  func(string) string
	}{
		{"no database", "admin", "correct horse battery staple\n", "RUNSTEN_DATABASE_URL", env(nil)},
		{"invalid username", "two words", "correct horse battery staple\n", "username", db},
		{"no password", "admin", "", "no password", db},
		{"short password", "admin", "short\n", "at least 15", db},
		{"database unreachable", "admin", "correct horse battery staple\n", "migrations", db},
	} {
		err := userCommand("create", tt.user, tt.getenv, pipe(t, tt.stdin), io.Discard)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

func TestHealthcheck(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("GET "+health.Path, health.OK())
	srv := httptest.NewServer(mux)
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	down := httptest.NewServer(mux)
	downAddr := down.Listener.Addr().String()
	down.Close()

	for _, tt := range []struct {
		name string
		args []string
		addr string
		ok   bool
	}{
		{"healthy, all interfaces", []string{"healthcheck"}, "0.0.0.0:" + port, true},
		{"not listening", []string{"healthcheck"}, downAddr, false},
		{"unknown command", []string{"serve"}, "0.0.0.0:" + port, false},
		{"unknown user command", []string{"user", "delete", "admin"}, "0.0.0.0:" + port, false},
	} {
		t.Setenv("RUNSTEN_API_ADDR", tt.addr)
		if err := run(tt.args); (err == nil) != tt.ok {
			t.Errorf("%s: run(%q) = %v", tt.name, tt.args, err)
		}
	}
}

// RUNSTEN_MQTT_PRIVATE_BROKERS, the former name, is read when the new one is absent, and
// told deprecated.
func TestPrivateDestinations(t *testing.T) {
	for _, tc := range []struct {
		env                   map[string]string
		want, deprecated, bad bool
	}{
		{map[string]string{}, true, false, false},
		{map[string]string{"RUNSTEN_PRIVATE_DESTINATIONS": "false"}, false, false, false},
		{map[string]string{"RUNSTEN_MQTT_PRIVATE_BROKERS": "false"}, false, true, false},
		{map[string]string{"RUNSTEN_PRIVATE_DESTINATIONS": "true", "RUNSTEN_MQTT_PRIVATE_BROKERS": "false"}, true, false, false},
		{map[string]string{"RUNSTEN_MQTT_PRIVATE_BROKERS": "often"}, true, true, true},
	} {
		got, deprecated, err := privateDestinations(env(tc.env), true)
		if got != tc.want || deprecated != tc.deprecated || (err != nil) != tc.bad {
			t.Errorf("%v: %v, %v, %v", tc.env, got, deprecated, err)
		}
	}
}
