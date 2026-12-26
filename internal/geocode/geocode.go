// Package geocode gives addresses to the positions of the accounts: its worker claims the
// cells the API asked for, one at a time, asks a reverse geocoder for each, and writes
// the answer. It knows neither HTTP nor the database: it declares its Store and its
// Geocoder, which the binary wires.
package geocode

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"runsten/internal/core"
	"runsten/internal/platform/clock"
)

// UserAgent identifies Runsten to the geocoders, as Nominatim's usage policy requires.
const UserAgent = "Runsten (+https://github.com/runsten-app/runsten)"

// Claim is a cell of an account the worker is to resolve.
type Claim struct {
	AccountID string
	Cell      core.GeoCell
}

// Store keeps the cells and their addresses.
type Store interface {
	// ClaimGeocoding claims the oldest unresolved cell of any account whose previous
	// claim is older than lease, attempted fewer than maxAttempts times; false when
	// there is none.
	ClaimGeocoding(ctx context.Context, at time.Time, lease time.Duration, maxAttempts int) (Claim, bool, error)
	// ResolveAddress writes the address of a claimed cell and its source, within its
	// account; its text empty when the geocoder knows none.
	ResolveAddress(ctx context.Context, c Claim, address core.Address, at time.Time) error
	// ReleaseGeocoding gives a claimed cell back, its attempt not counted: the geocoder
	// did not try it.
	ReleaseGeocoding(ctx context.Context, c Claim) error
}

// Geocoder gives the address of a position and the data it found it in: its text empty
// when it knows none, an error when it could not answer (the cell is then retried),
// wrapping a *QuotaError when its quota is spent (the worker then pauses).
type Geocoder interface {
	Reverse(ctx context.Context, p core.Position) (core.Address, error)
}

// Params are the worker's pace and retries.
type Params struct {
	// Interval separates two requests to the geocoder: at most one per interval, the
	// pace most providers ask for (Nominatim's: one per second).
	Interval time.Duration
	// Idle is the wait when no cell is to be resolved.
	Idle time.Duration
	// Lease is how long a claim holds: a failed request is retried after it.
	Lease time.Duration
	// MaxAttempts are the requests of a cell before giving up on it.
	MaxAttempts int
	// QuotaPause is how long the worker waits once the geocoder told its quota spent,
	// unless it said to wait longer. A daily quota comes back at a time the providers do
	// not all tell: a request every QuotaPause finds out, at little cost.
	QuotaPause time.Duration
}

// DefaultParams suit Nominatim's usage policy.
func DefaultParams() Params {
	return Params{Interval: time.Second, Idle: 5 * time.Second, Lease: 10 * time.Minute, MaxAttempts: 5, QuotaPause: 15 * time.Minute}
}

// QuotaError is a geocoder's refusal for its quota: spent for the day (402), or too many
// requests (429). The cell is not at fault: it is given back, and the worker pauses.
type QuotaError struct {
	Status int
	// RetryAfter is the wait the geocoder asked for; zero: it did not tell.
	RetryAfter time.Duration
}

func (e *QuotaError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("quota: status %d, retry after %v", e.Status, e.RetryAfter)
	}
	return fmt.Sprintf("quota: status %d", e.Status)
}

// StatusError is the error of a geocoder's response of a status other than 200: a
// *QuotaError for 402 (Payment Required) and 429 (Too Many Requests), with the seconds of
// its Retry-After header.
func StatusError(status int, retryAfter string) error {
	if status != 402 && status != 429 {
		return fmt.Errorf("status %d", status)
	}
	q := &QuotaError{Status: status}
	if s, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && s > 0 {
		q.RetryAfter = time.Duration(s) * time.Second
	}
	return q
}

// Address is the street and the town of a geocoder's address components, keyed as
// OpenStreetMap's (Nominatim's address, OpenCage's components, Geoapify's properties, their
// street as road): no house number, which a
// position read within meters cannot tell, and whose place before or after the street
// depends on the country. Without components: the first two parts of full, the full name.
func Address(components map[string]string, full string) string {
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(components[k]); v != "" {
				return v
			}
		}
		return ""
	}
	parts := []string{}
	for _, v := range []string{
		first("road", "pedestrian", "footway", "square", "place", "neighbourhood", "quarter", "suburb", "hamlet"),
		first("city", "town", "village", "municipality", "county"),
	} {
		if v != "" && (len(parts) == 0 || parts[len(parts)-1] != v) {
			parts = append(parts, v)
		}
	}
	if len(parts) > 0 || strings.TrimSpace(full) == "" {
		return strings.Join(parts, ", ")
	}
	names := strings.Split(full, ",")
	for i := range names {
		names[i] = strings.TrimSpace(names[i])
	}
	return strings.Join(names[:min(2, len(names))], ", ")
}

// Country is the ISO 3166-1 alpha-2 code of a geocoder's address components, their
// country_code (Nominatim's, OpenCage's and Geoapify's alike), in upper case: empty when it
// is not one.
func Country(components map[string]string) string {
	c := strings.ToUpper(strings.TrimSpace(components["country_code"]))
	if len(c) != 2 || strings.Trim(c, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return ""
	}
	return c
}

// Worker resolves the cells.
type Worker struct {
	store    Store
	geocoder Geocoder
	clk      clock.Clock
	params   Params
	log      *slog.Logger
	// paused is when the worker claims again, after a geocoder's quota was spent.
	paused time.Time
}

// New creates the worker.
func New(store Store, geocoder Geocoder, clk clock.Clock, params Params, log *slog.Logger) *Worker {
	return &Worker{store: store, geocoder: geocoder, clk: clk, params: params, log: log}
}

// PausedUntil is when the worker claims again after a geocoder's quota was spent; zero
// or past: it does not wait. Read it from the goroutine that runs the worker only.
func (w *Worker) PausedUntil() time.Time { return w.paused }

// Once resolves one cell, if one is to be: false when there was none, or while paused. A
// geocoder's failure leaves the cell to its next claim, and is no error of Once; its quota
// spent, the cell is given back and the worker pauses.
func (w *Worker) Once(ctx context.Context) (bool, error) {
	if w.clk.Now().Before(w.paused) {
		return false, nil
	}
	c, ok, err := w.store.ClaimGeocoding(ctx, w.clk.Now(), w.params.Lease, w.params.MaxAttempts)
	if err != nil || !ok {
		return false, err //nolint:wrapcheck // Store error, already has context
	}
	address, err := w.geocoder.Reverse(ctx, c.Cell.Center())
	if q := (*QuotaError)(nil); errors.As(err, &q) {
		pause := w.params.QuotaPause
		if pause <= 0 {
			pause = DefaultParams().QuotaPause // never a request per Interval against a spent quota
		}
		w.paused = w.clk.Now().Add(max(pause, q.RetryAfter))
		w.log.WarnContext(ctx, "reverse geocoding quota spent, paused", "error", err, "until", w.paused)
		if err := w.store.ReleaseGeocoding(ctx, c); err != nil {
			return true, fmt.Errorf("giving a cell back: %w", err)
		}
		return true, nil
	}
	if err != nil {
		// Neither the position nor the account in the logs: where a user was.
		w.log.WarnContext(ctx, "reverse geocoding failed, retried later", "error", err)
		return true, nil
	}
	if err := w.store.ResolveAddress(ctx, c, address, w.clk.Now()); err != nil {
		return true, fmt.Errorf("saving an address: %w", err)
	}
	return true, nil
}

// Run resolves the cells until ctx is canceled: one per Interval, then every Idle while
// none is to be.
func (w *Worker) Run(ctx context.Context) {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		next := w.params.Interval
		worked, err := w.Once(ctx)
		if err != nil && ctx.Err() == nil {
			w.log.ErrorContext(ctx, "geocoding", "error", err)
		}
		switch {
		case w.clk.Now().Before(w.paused):
			next = w.paused.Sub(w.clk.Now())
		case err != nil || !worked:
			next = w.params.Idle
		}
		t.Reset(next)
	}
}
