package opencage

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"runsten/internal/core"
	"runsten/internal/geocode"
)

var lyon = core.Position{Lat: 45.764, Lon: 4.8357}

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
	c, err := New(srv.URL+"/?key=secret", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return c, &got
}

func TestReverse(t *testing.T) {
	for _, tt := range []struct {
		name, body, want string
	}{
		{"street and city", `{"results":[{"components":{"_type":"building","house_number":"12","road":"Rue de la République","suburb":"2e Arrondissement","city":"Lyon","country":"France"},"formatted":"Rue de la République 12, 69002 Lyon, France"}],"status":{"code":200,"message":"OK"}}`, "Rue de la République, Lyon"},
		{"a village", `{"results":[{"components":{"road":"Route de Genas","village":"Chassieu"}}],"status":{"code":200,"message":"OK"}}`, "Route de Genas, Chassieu"},
		{"no components", `{"results":[{"formatted":"Parc de la Tête d'Or, Lyon, France"}],"status":{"code":200,"message":"OK"}}`, "Parc de la Tête d'Or, Lyon"},
		{"nothing there", `{"results":[],"status":{"code":200,"message":"OK"}}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, req := serve(t, http.StatusOK, tt.body)
			got, err := c.Reverse(context.Background(), lyon)
			if err != nil || got.Text != tt.want {
				t.Fatalf("Reverse = %q, %v, want %q", got.Text, err, tt.want)
			}
			if tt.want != "" && got.Source != core.OpenStreetMap {
				t.Errorf("source %+v, want OpenStreetMap's", got.Source)
			}
			q := req.URL.Query()
			if req.URL.Path != "/geocode/v1/json" || q.Get("q") != "45.764 4.8357" || q.Get("key") != "secret" ||
				q.Get("no_record") != "1" || q.Get("no_annotations") != "1" || q.Get("limit") != "1" {
				t.Errorf("request %s", req.URL)
			}
			if req.Header.Get("User-Agent") != geocode.UserAgent {
				t.Errorf("User-Agent %q", req.Header.Get("User-Agent"))
			}
		})
	}
}

func TestReverseQuota(t *testing.T) {
	for _, status := range []int{http.StatusPaymentRequired, http.StatusTooManyRequests} {
		c, _ := serve(t, status, `{"results":[],"status":{"code":402,"message":"quota exceeded"}}`)
		_, err := c.Reverse(context.Background(), lyon)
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
		"key refused":   {http.StatusUnauthorized, ""},
		"key disabled":  {http.StatusForbidden, ""},
		"not json":      {http.StatusOK, "<html>"},
		"server broken": {http.StatusServiceUnavailable, ""},
	} {
		c, _ := serve(t, tt.status, tt.body)
		_, err := c.Reverse(context.Background(), lyon)
		var q *geocode.QuotaError
		if err == nil || errors.As(err, &q) {
			t.Errorf("%s: %v, want an error, not of quota", name, err)
		}
	}
	// Unreachable: the error tells neither the position nor the key.
	c, err := New("http://127.0.0.1:1/?key=secret", http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Reverse(context.Background(), lyon); err == nil || strings.Contains(err.Error(), "45.764") ||
		strings.Contains(err.Error(), "secret") {
		t.Errorf("unreachable: %v", err)
	}
	// A malformed redirect: its Location, the key in it, raw or escaped, never told.
	for _, location := range []string{"http://[::1%zz]/?key=secret", "http://[::1%zz]/?key=%73ecret"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
		}))
		t.Cleanup(srv.Close)
		if c, err = New(srv.URL+"/?key=secret", srv.Client()); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Reverse(context.Background(), lyon); err == nil || strings.Contains(err.Error(), "secret") ||
			strings.Contains(err.Error(), "%73ecret") {
			t.Errorf("malformed redirect %s: %v", location, err)
		}
	}
	for _, bad := range []string{"", "api.opencagedata.com", "ftp://api.opencagedata.com?key=k", "https://?key=k", "https://api.opencagedata.com"} {
		_, err := New(bad, http.DefaultClient)
		if err == nil {
			t.Errorf("New(%q): no error", bad)
		}
	}
	// The key is never in New's error.
	if _, err := New("ftp://api.opencagedata.com?key=secret", http.DefaultClient); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("New's error tells the key: %v", err)
	}
}
