package tesla

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The recorded responses of a Model Y Long Range AWD, Europe, anonymised: the VIN
// without its serial, the identifiers, the name, the position (Brussels' Grand-Place),
// the keys and blobs masked.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name)) //nolint:gosec // repository file
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const (
	fixtureID  = "1234567890123456"
	fixtureVIN = "LRWYGCEK9MC000000"
	token      = "access-token"
)

// fakeAPI serves the Owner API's paths from the fixtures, and fails the test on any
// other request: a wake_up above all.
func fakeAPI(t *testing.T) *Client {
	t.Helper()
	mux := http.NewServeMux()
	auth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}
	serve := func(name string) http.HandlerFunc {
		return auth(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(fixture(t, name)) })
	}
	mux.HandleFunc("GET /api/1/products", serve("products.json"))
	mux.HandleFunc("GET /api/1/vehicles/"+fixtureID, serve("vehicle.json"))
	mux.HandleFunc("GET /api/1/vehicles/"+fixtureID+"/vehicle_data", auth(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("endpoints"); !strings.Contains(got, "location_data") || !strings.Contains(got, "vehicle_state") {
			t.Errorf("endpoints = %q", got)
		}
		_, _ = w.Write(fixture(t, "vehicle_data.json"))
	}))
	mux.HandleFunc("GET /api/1/vehicles/asleep/vehicle_data", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusRequestTimeout)
		_, _ = w.Write(fixture(t, "vehicle_data-408.json"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return NewClient(Hosts{API: srv.URL + "/", Auth: srv.URL}, srv.Client())
}

func TestProductsVehicleAndData(t *testing.T) {
	c := fakeAPI(t)
	ctx := context.Background()
	ps, err := c.Products(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Product{{ID: fixtureID, VIN: fixtureVIN}}; !reflect.DeepEqual(ps, want) {
		t.Errorf("products = %+v", ps)
	}

	raw, err := c.Vehicle(ctx, token, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := StateOf(raw); err != nil || st != Online {
		t.Errorf("state = %q, %v", st, err)
	}

	raw, err = c.VehicleData(ctx, token, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := StateOf(raw); err != nil || st != Online {
		t.Errorf("vehicle_data state = %q, %v", st, err)
	}
	// What plays is gone, the rest kept.
	if bytes.Contains(raw, []byte("media_info")) || bytes.Contains(raw, []byte("now_playing")) {
		t.Error("media_info kept")
	}
	want, _ := Normalize(VehicleData, fixture(t, "vehicle_data.json"))
	if got, err := Normalize(VehicleData, raw); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("normalized: %+v, %v", got, err)
	}
	wantH, _ := NormalizeHealth(VehicleData, fixture(t, "vehicle_data.json"))
	if got, err := NormalizeHealth(VehicleData, raw); err != nil || !reflect.DeepEqual(got, wantH) {
		t.Errorf("health: %+v, %v", got, err)
	}

	_, err = c.VehicleData(ctx, token, "asleep")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Kind != KindUnavailable || ae.Endpoint != "vehicle_data" ||
		ae.Message != "vehicle unavailable: vehicle is offline or asleep" {
		t.Errorf("asleep: %#v", err)
	}

	_, err = c.Products(ctx, "expired")
	if !errors.As(err, &ae) || ae.Kind != KindUnauthorized {
		t.Errorf("expired: %v", err)
	}
}

func TestProductsKeepsVehiclesOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// A Powerwall has no VIN, and an energy site's id is no number; an id beyond
		// float64's exact integers without id_s, as a number then as a string with an escape.
		_, _ = w.Write([]byte(`{"response": [
			{"energy_site_id": 42, "resource_type": "battery"},
			{"id": "STE20230101-00001", "energy_site_id": 43, "resource_type": "wall_connector"},
			{"id": 12345678901234567891, "vin": "5YJ3E1EA7KF000001"},
			{"id": "1234567890123456789\u0030", "vin": "5YJ3E1EA7KF000002"}
		], "count": 4}`))
	}))
	t.Cleanup(srv.Close)
	ps, err := NewClient(Hosts{API: srv.URL}, srv.Client()).Products(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	want := []Product{
		{ID: "12345678901234567891", VIN: "5YJ3E1EA7KF000001"},
		{ID: "12345678901234567890", VIN: "5YJ3E1EA7KF000002"},
	}
	if !reflect.DeepEqual(ps, want) {
		t.Errorf("products = %+v", ps)
	}
}

func TestWithoutMedia(t *testing.T) {
	for _, raw := range []string{
		`{"response": null, "error": "x"}`,
		`{"response": {"charge_state": {}}}`,
		`{"response": {"vehicle_state": {"odometer": 1}}}`,
		`{"response": "odd"}`,
	} {
		if got, err := withoutMedia([]byte(raw)); err != nil || string(got) != raw {
			t.Errorf("%s: %s, %v", raw, got, err)
		}
	}
	got, err := withoutMedia([]byte(`{"response": {"vehicle_state": {"odometer": 1, "media_info": {"now_playing_title": "x"}}}, "x": [1]}`))
	if err != nil || string(got) != `{"response":{"vehicle_state":{"odometer":1}},"x":[1]}` {
		t.Errorf("%s, %v", got, err)
	}
	if _, err := withoutMedia([]byte(`[`)); err == nil {
		t.Error("invalid JSON: no error")
	}
}

func TestStateOf(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want State
		err  bool
	}{
		{`{"response": {"state": "offline"}}`, Offline, false},
		{`{"response": {"state": "asleep"}}`, Asleep, false},
		{`{"response": null, "error": "x"}`, "", true},
		{`{"response": {}}`, "", true},
		{`not json`, "", true},
	} {
		got, err := StateOf([]byte(tc.raw))
		if got != tc.want || (err != nil) != tc.err {
			t.Errorf("%s: %q, %v", tc.raw, got, err)
		}
	}
}

// tokenServer answers the token endpoint with status and body, after checking the form.
func tokenServer(t *testing.T, status int, body string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/oauth2/v3/token" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		for k, v := range map[string]string{
			"grant_type": "refresh_token", "client_id": "ownerapi", "refresh_token": "refresh-1",
			"scope": "openid email offline_access",
		} {
			if got := r.PostForm.Get(k); got != v {
				t.Errorf("%s = %q", k, got)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
}

func TestRefresh(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		status int
		body   string
		want   Tokens
		kind   Kind
		code   string
		err    bool
	}{
		{
			"rotated", 200, `{"access_token": "a", "refresh_token": "refresh-2", "expires_in": 28800, "token_type": "Bearer"}`,
			Tokens{Access: "a", ExpiresIn: 8 * time.Hour, Refresh: "refresh-2"},
			0, "", false,
		},
		{
			"kept", 200, `{"access_token": "a", "expires_in": 28800, "token_type": "bearer"}`,
			Tokens{Access: "a", ExpiresIn: 8 * time.Hour, Refresh: "refresh-1"},
			0, "", false,
		},
		{"no token", 200, `{"expires_in": 28800, "token_type": "Bearer"}`, Tokens{}, KindOther, "", true},
		{
			"invalid grant", 400, `{"error": "invalid_grant", "error_description": "The refresh_token is invalid"}`,
			Tokens{},
			KindTokenRefused, "invalid_grant", true,
		},
		{"login required", 401, `{"error": "login_required"}`, Tokens{}, KindTokenRefused, "login_required", true},
		{"other", 400, `{"error": "invalid_request"}`, Tokens{}, KindOther, "invalid_request", true},
		{"server", 503, `<html>down</html>`, Tokens{}, KindOther, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(tokenServer(t, tc.status, tc.body))
			t.Cleanup(srv.Close)
			c := NewClient(Hosts{API: srv.URL, Auth: srv.URL + "/oauth2/v3/"}, srv.Client())
			got, err := c.Refresh(ctx, "refresh-1")
			if (err != nil) != tc.err || got != tc.want {
				t.Fatalf("got %+v, %v", got, err)
			}
			var ae *APIError
			if errors.As(err, &ae) {
				if ae.Kind != tc.kind || ae.Code != tc.code || ae.TokenRefused() != (tc.kind == KindTokenRefused) {
					t.Errorf("error %#v", ae)
				}
			} else if tc.kind != KindOther {
				t.Errorf("err = %v, want an APIError", err)
			}
		})
	}
}

// TestRefreshRequiresTLS13: below it, the authentication gives a token the Owner API
// refuses. The API's own calls keep the client's settings.
func TestRefreshRequiresTLS13(t *testing.T) {
	srv := httptest.NewUnstartedServer(tokenServer(t, 200, `{"access_token": "a", "expires_in": 1, "token_type": "Bearer"}`))
	srv.TLS = &tls.Config{MaxVersion: tls.VersionTLS12} //nolint:gosec // the server the client must refuse
	srv.StartTLS()
	t.Cleanup(srv.Close)
	hc := srv.Client()
	c := NewClient(Hosts{API: srv.URL, Auth: srv.URL + "/oauth2/v3"}, hc)
	if _, err := c.Refresh(context.Background(), "refresh-1"); err == nil || !strings.Contains(err.Error(), "protocol version") {
		t.Errorf("TLS 1.2: %v", err)
	}
	if v := hc.Transport.(*http.Transport).TLSClientConfig.MinVersion; v == tls.VersionTLS13 { //nolint:forcetypeassert // httptest's
		t.Error("the caller's transport was changed")
	}

	// A transport the client cannot hold to TLS 1.3 refreshes nothing.
	c = NewClient(Hosts{Auth: srv.URL}, &http.Client{Transport: roundTripper(nil)})
	if _, err := c.Refresh(context.Background(), "refresh-1"); !errors.Is(err, errAuthTransport) {
		t.Errorf("custom transport: %v", err)
	}
	// Nor one with its own TLS dialer, which would ignore the TLS configuration.
	dialer := &http.Transport{DialTLSContext: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("unused") }}
	c = NewClient(Hosts{Auth: srv.URL}, &http.Client{Transport: dialer})
	if _, err := c.Refresh(context.Background(), "refresh-1"); !errors.Is(err, errAuthTransport) {
		t.Errorf("TLS dialer: %v", err)
	}
	// Without a transport, the default one, held to TLS 1.3.
	c = NewClient(Hosts{Auth: srv.URL}, &http.Client{})
	if c.authHC.Transport.(*http.Transport).TLSClientConfig.MinVersion != tls.VersionTLS13 { //nolint:forcetypeassert // the client's
		t.Error("default transport not held to TLS 1.3")
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestAPIErrors: each response is the kind the collector acts on.
func TestAPIErrors(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		status  int
		header  http.Header
		body    string
		kind    Kind
		retry   time.Duration
		message string
	}{
		{
			"expired", 401, nil, `{"response": null, "error": "invalid bearer token", "error_description": ""}`,
			KindUnauthorized, 0, "invalid bearer token",
		},
		{
			"owner api closed", 403, nil, `{"response": null, "error": "forbidden, see https://developer.tesla.com/docs/fleet-api"}`,
			KindOwnerAPIClosed, 0, "forbidden, see https://developer.tesla.com/docs/fleet-api",
		},
		{"other 403", 403, nil, `{"response": null, "error": "forbidden"}`, KindOther, 0, "forbidden"},
		{
			"rate limited", 429,
			http.Header{"Retry-After": {"30"}},
			`{"error": "too many requests"}`,
			KindRateLimited, 30 * time.Second, "too many requests",
		},
		{"rate limited, a date", 429, http.Header{
			"Retry-After": {"Mon, 26 Oct 2026 10:02:00 GMT"}, "Date": {"Mon, 26 Oct 2026 10:00:00 GMT"},
		}, ``, KindRateLimited, 2 * time.Minute, ""},
		{"rate limited, nothing said", 429, nil, `{}`, KindRateLimited, 5 * time.Minute, "{}"},
		{
			"rate limited, beyond a Duration", 429,
			http.Header{"Retry-After": {"10000000000"}},
			`{}`,
			KindRateLimited, math.MaxInt64 / time.Second * time.Second, "{}",
		},
		{"server", 502, nil, `<html>Bad gateway</html>`, KindOther, 0, "<html>Bad gateway</html>"},
		{
			"a VIN masked", 404, nil, `{"response": null, "error": "not_found", "error_description": "vehicle LRWYGCEK9MC000000 not found"}`,
			KindOther, 0, "vehicle [VIN] not found",
		},
		{"408 of a list", 408, nil, `{"error": "timeout"}`, KindOther, 0, "timeout"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range tc.header {
					w.Header()[k] = v
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)
			_, err := NewClient(Hosts{API: srv.URL}, srv.Client()).Products(ctx, token)
			var ae *APIError
			if !errors.As(err, &ae) {
				t.Fatalf("err = %v", err)
			}
			if ae.Kind != tc.kind || ae.RetryIn != tc.retry || ae.Message != tc.message || ae.Status != tc.status || ae.Code != "" {
				t.Errorf("%#v", ae)
			}
			if strings.Contains(err.Error(), fixtureVIN) {
				t.Errorf("VIN in %q", err)
			}
		})
	}
}

func TestAPIErrorText(t *testing.T) {
	e := &APIError{Endpoint: "products", Status: 429, Message: "slow down", Headers: []string{"Retry-After=30"}}
	if got := e.Error(); got != "products: HTTP 429: slow down [Retry-After=30]" {
		t.Errorf("%q", got)
	}
	e = &APIError{Endpoint: "token", Status: 400, Code: "invalid_grant", Message: "expired"}
	if got := e.Error(); got != "token: HTTP 400 invalid_grant: expired" {
		t.Errorf("%q", got)
	}
	if _, m := errorBody([]byte(strings.Repeat("x", 300))); len(m) != 200 {
		t.Errorf("message of %d bytes", len(m))
	}
}

func TestInvalidResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Hosts{API: srv.URL}, srv.Client())
	if _, err := c.VehicleData(context.Background(), token, "1"); err == nil {
		t.Error("vehicle_data: no error")
	}
	srv.Close()
	if _, err := c.Vehicle(context.Background(), token, "1"); err == nil {
		t.Error("closed server: no error")
	}
}

// TestVehicleDataCachedErrors: a 404 tells Tesla holds nothing, a 412 that the car does not
// support it; on any other call they mean nothing of the kind.
func TestVehicleDataCachedErrors(t *testing.T) {
	ctx := context.Background()
	for status, kind := range map[int]Kind{404: KindNotCached, 412: KindCacheUnsupported, 502: KindOther, 429: KindRateLimited} {
		var path string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path = r.URL.Path
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"response": null, "error": "x"}`))
		}))
		c := NewClient(Hosts{API: srv.URL}, srv.Client())
		_, err := c.VehicleDataCached(ctx, token, "123")
		var ae *APIError
		if !errors.As(err, &ae) || ae.Kind != kind || ae.Endpoint != "vehicle_data_cached" {
			t.Errorf("%d: %v", status, err)
		}
		if path != "/api/1/vehicles/123/vehicle_data_cached" {
			t.Errorf("path %q", path)
		}
		if status == 404 {
			if _, err := c.Vehicle(ctx, token, "123"); !errors.As(err, &ae) || ae.Kind != KindOther {
				t.Errorf("404 of vehicle: %v", err)
			}
		}
		srv.Close()
	}
}

func TestBusyOf(t *testing.T) {
	wrap := func(vs, cs string) []byte {
		var parts []string
		if vs != "" {
			parts = append(parts, `"vehicle_state":{`+vs+`}`)
		}
		if cs != "" {
			parts = append(parts, `"climate_state":{`+cs+`}`)
		}
		return []byte(`{"response":{` + strings.Join(parts, ",") + `}}`)
	}
	for _, tt := range []struct {
		name string
		raw  []byte
		want bool
	}{
		{"fixture idle", fixture(t, "vehicle_data.json"), false},
		{"empty response", []byte(`{}`), false},
		{"idle fields all off", wrap(`"is_user_present":false,"df":0,"dr":0,"pf":0,"pr":0,"ft":0,"rt":0,"sentry_mode":false`, `"is_climate_on":false,"is_preconditioning":false,"climate_keeper_mode":"off","cabin_overheat_protection_actively_cooling":false`), false},
		{"user present", wrap(`"is_user_present":true`, ""), true},
		{"driver front door open", wrap(`"df":1`, ""), true},
		{"driver rear door open", wrap(`"dr":1`, ""), true},
		{"passenger front door open", wrap(`"pf":1`, ""), true},
		{"passenger rear door open", wrap(`"pr":1`, ""), true},
		{"front trunk open", wrap(`"ft":1`, ""), true},
		{"rear trunk open", wrap(`"rt":2`, ""), true},
		{"windows open alone not busy", wrap(`"fd_window":1,"fp_window":2,"rd_window":1,"rp_window":1`, ""), false},
		{"sentry mode alone not busy", wrap(`"sentry_mode":true`, ""), false},
		{"climate on keeper off", wrap("", `"is_climate_on":true,"climate_keeper_mode":"off","cabin_overheat_protection_actively_cooling":false`), true},
		{"climate on keeper absent", wrap("", `"is_climate_on":true`), true},
		{"preconditioning on keeper off", wrap("", `"is_preconditioning":true,"climate_keeper_mode":"off","cabin_overheat_protection_actively_cooling":false`), true},
		{"climate on with COP enabled not cooling", wrap("", `"is_climate_on":true,"climate_keeper_mode":"off","cabin_overheat_protection":"On","cabin_overheat_protection_actively_cooling":false`), true},
		{"climate on in dog mode not busy", wrap("", `"is_climate_on":true,"climate_keeper_mode":"dog"`), false},
		{"climate on in camp mode not busy", wrap("", `"is_climate_on":true,"climate_keeper_mode":"camp"`), false},
		{"climate on in keep mode not busy", wrap("", `"is_climate_on":true,"climate_keeper_mode":"on"`), false},
		{"preconditioning in dog mode not busy", wrap("", `"is_preconditioning":true,"climate_keeper_mode":"dog"`), false},
		{"climate on with COP actively cooling not busy", wrap("", `"is_climate_on":true,"climate_keeper_mode":"off","cabin_overheat_protection_actively_cooling":true`), false},
		{"preconditioning with COP actively cooling not busy", wrap("", `"is_preconditioning":true,"climate_keeper_mode":"off","cabin_overheat_protection_actively_cooling":true`), false},
		{"dog mode with user present is busy", wrap(`"is_user_present":true`, `"is_climate_on":true,"climate_keeper_mode":"dog"`), true},
		{"COP cooling with door open is busy", wrap(`"rt":1`, `"is_climate_on":true,"climate_keeper_mode":"off","cabin_overheat_protection_actively_cooling":true`), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := BusyOf(tt.raw)
			if err != nil {
				t.Fatalf("BusyOf: %v", err)
			}
			if got != tt.want {
				t.Errorf("BusyOf = %v, want %v", got, tt.want)
			}
		})
	}
	if _, err := BusyOf([]byte(`{`)); err == nil {
		t.Error("invalid JSON: no error")
	}
}
