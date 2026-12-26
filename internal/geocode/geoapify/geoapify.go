// Package geoapify is a reverse geocoder speaking Geoapify's API
// (https://apidocs.geoapify.com/docs/geocoding/reverse-geocoding/), whose free plan allows
// a few thousand requests a day. It implements geocode.Geocoder.
package geoapify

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

// Credit is Geoapify's own credit: its terms let its answers be kept, indefinitely and on
// the free plan, as long as "Powered by Geoapify", linking to its site, stays near the
// addresses (https://www.geoapify.com/reverse-geocoding-api/, "Can I store my reverse
// geocoding results?").
var Credit = core.Credit{Text: "Powered by Geoapify", URL: "https://www.geoapify.com/"}

// maxBody bounds a response: one feature is a few kilobytes.
const maxBody = 1 << 20

// Client asks Geoapify for addresses.
type Client struct {
	base *url.URL
	key  string
	http *http.Client
}

// New checks the URL of the service: http(s), its query holding the key (apiKey=), kept
// for every request. Its errors never tell the key.
func New(base string, hc *http.Client) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errors.New("geocoder URL: an http(s) URL expected, as https://api.geoapify.com?apiKey=…")
	}
	key := u.Query().Get("apiKey")
	if key == "" {
		return nil, errors.New("geocoder URL: Geoapify's key expected in its query, as https://api.geoapify.com?apiKey=…")
	}
	return &Client{base: u, key: key, http: hc}, nil
}

// response is what Runsten reads of Geoapify's GeoJSON answer; Features nil: the answer
// is no GeoJSON.
type response struct {
	Features *[]struct {
		Properties map[string]any `json:"properties"`
	} `json:"features"`
}

// Reverse implements geocode.Geocoder: the street and the town of the position
// (geocode.Address) and the data it comes from, empty when Geoapify knows none (at sea).
// Errors never tell the position nor the key; 402 and 429 are a *geocode.QuotaError.
func (c *Client) Reverse(ctx context.Context, p core.Position) (core.Address, error) {
	u := *c.base
	u.Path = strings.TrimSuffix(u.Path, "/") + "/v1/geocode/reverse"
	q := u.Query()
	q.Set("lat", strconv.FormatFloat(p.Lat, 'f', -1, 64))
	q.Set("lon", strconv.FormatFloat(p.Lon, 'f', -1, 64))
	q.Set("limit", "1")
	q.Set("format", "geojson") // the only answer read, whatever the URL says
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
	if r.Features == nil {
		return core.Address{}, errors.New("reverse geocoding: no features in the response")
	}
	features := *r.Features
	if len(features) == 0 {
		return core.Address{}, nil
	}
	// The properties are keyed as OpenStreetMap's, but for the street; those that are no
	// strings (the rank, the coordinates) are left out.
	components := map[string]string{}
	for k, v := range features[0].Properties {
		if s, ok := v.(string); ok {
			components[k] = s
		}
	}
	if components["road"] == "" {
		components["road"] = components["street"]
	}
	full, _ := features[0].Properties["formatted"].(string)
	return core.Address{Text: geocode.Address(components, full), Source: sourceOf(features[0].Properties), Country: geocode.Country(components)}, nil
}

// sourceOf is the data a feature comes from, as its datasource tells it, which varies
// from one answer to the next (OpenStreetMap, OpenAddresses…); OpenStreetMap's, Geoapify's
// main source, when it tells neither an attribution nor another source; another source
// without an attribution is credited by its name.
func sourceOf(properties map[string]any) core.AddressSource {
	d, _ := properties["datasource"].(map[string]any)
	text := func(k string) string {
		s, _ := d[k].(string)
		return strings.TrimSpace(s)
	}
	name, attribution := text("sourcename"), text("attribution")
	if attribution == "" && (name == "" || name == core.OpenStreetMap.Name) {
		return core.OpenStreetMap
	}
	if attribution == "" {
		attribution = name
	}
	link := text("url")
	if u, err := url.Parse(link); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		link = "" // shown as a link: never another scheme
	}
	return core.AddressSource{Name: name, Attribution: attribution, URL: link}
}
