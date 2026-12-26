// Package opencage is a reverse geocoder speaking OpenCage's API
// (https://opencagedata.com/api), which allows keeping its answers and can be told not to
// log the requests (no_record). It implements geocode.Geocoder.
package opencage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"runsten/internal/core"
	"runsten/internal/geocode"
)

// maxBody bounds a response: one result is a few kilobytes.
const maxBody = 1 << 20

// Client asks OpenCage for addresses.
type Client struct {
	base *url.URL
	key  string
	http *http.Client
}

// New checks the URL of the service: http(s), its query holding the key (key=), kept for
// every request. Its errors never tell the key.
func New(base string, hc *http.Client) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errors.New("geocoder URL: an http(s) URL expected, as https://api.opencagedata.com?key=…")
	}
	key := u.Query().Get("key")
	if key == "" {
		return nil, errors.New("geocoder URL: OpenCage's key expected in its query, as https://api.opencagedata.com?key=…")
	}
	return &Client{base: u, key: key, http: hc}, nil
}

// response is what Runsten reads of OpenCage's JSON answer.
type response struct {
	Results []struct {
		Components map[string]any `json:"components"`
		Formatted  string         `json:"formatted"`
	} `json:"results"`
}

// Reverse implements geocode.Geocoder: the street and the town of the position
// (geocode.Address) from OpenStreetMap's data, empty when OpenCage knows none (at sea). Errors never tell the
// position nor the key; 402 (the day's quota) and 429 are a *geocode.QuotaError.
func (c *Client) Reverse(ctx context.Context, p core.Position) (core.Address, error) {
	u := *c.base
	u.Path = strings.TrimSuffix(u.Path, "/") + "/geocode/v1/json"
	q := u.Query()
	q.Set("q", strconv.FormatFloat(p.Lat, 'f', -1, 64)+" "+strconv.FormatFloat(p.Lon, 'f', -1, 64))
	q.Set("no_annotations", "1")
	q.Set("no_record", "1") // OpenCage keeps no log of the request
	q.Set("limit", "1")
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return core.Address{}, errors.New("reverse geocoding: building the request")
	}
	req.Header.Set("User-Agent", geocode.UserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// A *url.Error holds the URL, hence the position and the key: only its cause goes on,
		// unless it may tell the key still, in any encoding: a redirect's Location, which
		// net/http quotes when it cannot parse it.
		if ue := (*url.Error)(nil); errors.As(err, &ue) {
			err = ue.Err
		}
		if msg := err.Error(); strings.Contains(msg, "Location") || strings.Contains(msg, c.key) {
			return core.Address{}, errors.New("reverse geocoding: the request failed")
		}
		return core.Address{}, fmt.Errorf("reverse geocoding: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return core.Address{}, fmt.Errorf("reverse geocoding: %w", geocode.StatusError(resp.StatusCode, resp.Header.Get("Retry-After")))
	}
	var r response
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&r); err != nil {
		return core.Address{}, fmt.Errorf("reverse geocoding: reading the response: %w", err)
	}
	if len(r.Results) == 0 {
		return core.Address{}, nil
	}
	// The components are strings, but for a few (ISO codes, _category): those are left out.
	components := map[string]string{}
	for k, v := range r.Results[0].Components {
		if s, ok := v.(string); ok {
			components[k] = s
		}
	}
	// OpenCage's attribution guide asks for OpenStreetMap's credit, its main source; its
	// own is not required.
	return core.Address{Text: geocode.Address(components, r.Results[0].Formatted), Source: core.OpenStreetMap, Country: geocode.Country(components)}, nil
}
