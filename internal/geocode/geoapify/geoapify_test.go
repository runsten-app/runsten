package geoapify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"runsten/internal/core"
	"runsten/internal/geocode"
)

var uccle = core.Position{Lat: 50.8037, Lon: 4.3729}

func serve(t *testing.T, status int, body string) (*Client, *http.Request) {
	t.Helper()
	var got http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = *r
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL+"/?apiKey=secret", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return c, &got
}

func TestReverse(t *testing.T) {
	for _, tt := range []struct {
		name, body, want string
	}{
		{"street and city", `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"datasource":{"sourcename":"openstreetmap"},"housenumber":"12","street":"Avenue Brugmann","suburb":"Uccle","city":"Brussels","county":"Brussels-Capital","country":"Belgium","lat":50.8037,"lon":4.3729,"formatted":"Avenue Brugmann 12, 1180 Uccle, Belgium","rank":{"importance":0.1}},"geometry":{"type":"Point","coordinates":[4.3729,50.8037]}}]}`, "Avenue Brugmann, Brussels"},
		{"a village", `{"features":[{"properties":{"street":"Chaussée de Waterloo","village":"Rhode-Saint-Genèse"}}]}`, "Chaussée de Waterloo, Rhode-Saint-Genèse"},
		{"no street", `{"features":[{"properties":{"suburb":"Uccle","city":"Brussels"}}]}`, "Uccle, Brussels"},
		{"only formatted", `{"features":[{"properties":{"formatted":"Bois de la Cambre, Brussels, Belgium"}}]}`, "Bois de la Cambre, Brussels"},
		{"nothing there", `{"type":"FeatureCollection","features":[]}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, req := serve(t, http.StatusOK, tt.body)
			got, err := c.Reverse(context.Background(), uccle)
			if err != nil || got.Text != tt.want {
				t.Fatalf("Reverse = %q, %v, want %q", got.Text, err, tt.want)
			}
			q := req.URL.Query()
			if req.URL.Path != "/v1/geocode/reverse" || q.Get("lat") != "50.8037" || q.Get("lon") != "4.3729" ||
				q.Get("apiKey") != "secret" || q.Get("limit") != "1" || q.Get("format") != "geojson" {
				t.Errorf("request %s", req.URL)
			}
			if req.Header.Get("User-Agent") != geocode.UserAgent {
				t.Errorf("User-Agent %q", req.Header.Get("User-Agent"))
			}
		})
	}
}

// The data an address comes from varies from one answer to the next, each crediting its
// own: OpenStreetMap's by default.
func TestReverseSource(t *testing.T) {
	const feature = `{"features":[{"properties":{"street":"Rue Nationale","city":"Lille","datasource":%s}}]}`
	for _, tt := range []struct {
		name, datasource string
		want             core.AddressSource
	}{
		{
			"OpenAddresses", `{"sourcename":"openaddresses","attribution":"© OpenAddresses contributors","license":"BSD-3-Clause License","url":"https://github.com/openaddresses/openaddresses"}`,
			core.AddressSource{Name: "openaddresses", Attribution: "© OpenAddresses contributors", URL: "https://github.com/openaddresses/openaddresses"},
		},
		{
			"OpenStreetMap", `{"sourcename":"openstreetmap","attribution":"© OpenStreetMap contributors","license":"Open Database License","url":"https://www.openstreetmap.org/copyright"}`,
			core.OpenStreetMap,
		},
		{"no attribution", `{"sourcename":"openstreetmap"}`, core.OpenStreetMap},
		{"no datasource", `null`, core.OpenStreetMap},
		{"another source without an attribution", `{"sourcename":"whosonfirst"}`, core.AddressSource{Name: "whosonfirst", Attribution: "whosonfirst"}},
		{
			"a link of another scheme", `{"sourcename":"x","attribution":"© X","url":"javascript:alert(1)"}`,
			core.AddressSource{Name: "x", Attribution: "© X"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := serve(t, http.StatusOK, fmt.Sprintf(feature, tt.datasource))
			got, err := c.Reverse(context.Background(), uccle)
			if err != nil || got.Text != "Rue Nationale, Lille" || got.Source != tt.want {
				t.Fatalf("Reverse = %+v, %v, want the source %+v", got, err, tt.want)
			}
		})
	}
}

func TestReverseQuota(t *testing.T) {
	for _, status := range []int{http.StatusPaymentRequired, http.StatusTooManyRequests} {
		c, _ := serve(t, status, `{"statusCode":429,"error":"Too Many Requests"}`)
		_, err := c.Reverse(context.Background(), uccle)
		if q := (*geocode.QuotaError)(nil); !errors.As(err, &q) || q.Status != status || q.RetryAfter.Seconds() != 60 {
			t.Errorf("%d: %v, want a quota error, retried after a minute", status, err)
		}
	}
}

func TestReverseFailures(t *testing.T) {
	for name, tt := range map[string]struct {
		status int
		body   string
	}{
		"key refused":   {http.StatusUnauthorized, `{"statusCode":401,"error":"Unauthorized","message":"Invalid apiKey"}`},
		"not json":      {http.StatusOK, "<html>"},
		"not geojson":   {http.StatusOK, `{"results":[{"street":"Avenue Brugmann","city":"Brussels"}]}`},
		"server broken": {http.StatusServiceUnavailable, ""},
	} {
		c, _ := serve(t, tt.status, tt.body)
		_, err := c.Reverse(context.Background(), uccle)
		var q *geocode.QuotaError
		if err == nil || errors.As(err, &q) {
			t.Errorf("%s: %v, want an error, not of quota", name, err)
		}
	}
	// Unreachable: the error tells neither the position nor the key.
	c, err := New("http://127.0.0.1:1/?apiKey=secret", http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Reverse(context.Background(), uccle); err == nil || strings.Contains(err.Error(), "50.8037") ||
		strings.Contains(err.Error(), "secret") {
		t.Errorf("unreachable: %v", err)
	}
	// A malformed redirect: its Location, the key in it, raw or escaped, never told.
	for _, location := range []string{"http://[::1%zz]/?apiKey=secret", "http://[::1%zz]/?apiKey=%73ecret"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
		}))
		t.Cleanup(srv.Close)
		if c, err = New(srv.URL+"/?apiKey=secret", srv.Client()); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Reverse(context.Background(), uccle); err == nil || strings.Contains(err.Error(), "secret") ||
			strings.Contains(err.Error(), "%73ecret") {
			t.Errorf("malformed redirect %s: %v", location, err)
		}
	}
	for _, bad := range []string{"", "api.geoapify.com", "ftp://api.geoapify.com?apiKey=k", "https://?apiKey=k", "https://api.geoapify.com", "https://api.geoapify.com?key=k"} {
		if _, err := New(bad, http.DefaultClient); err == nil {
			t.Errorf("New(%q): no error", bad)
		}
	}
	// The key is never in New's error.
	if _, err := New("ftp://api.geoapify.com?apiKey=secret", http.DefaultClient); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("New's error tells the key: %v", err)
	}
}
