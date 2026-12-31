// Package fuelprice reads the average pump prices of the European Union's countries, week
// by week since 2005, from the European Commission's Weekly Oil Bulletin (CC BY 4.0). It
// asks for nothing until an account wants them, and then for the bulletin's file only,
// whole: no vehicle, date or position leaves the instance. It implements api.FuelPrices.
package fuelprice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"runsten/internal/core"
	"runsten/internal/platform/clock"
)

// DefaultURL is the bulletin's "Price developments 2005 onwards", the same document from
// one week to the next.
const DefaultURL = "https://energy.ec.europa.eu/document/download/906e60ca-8b6a-44e7-8589-652854d2fd3f_en"

// UserAgent identifies Runsten.
const UserAgent = "Runsten (+https://github.com/runsten-app/runsten)"

const (
	// maxBody caps the file: 4.5 MB in 2026, some 200 kB more a year.
	maxBody = 32 << 20
	// published is how long after its Monday a week is in the bulletin, by the Thursday.
	published = 3 * 24 * time.Hour
	week      = 7 * 24 * time.Hour
	// Between two reads: a day at least, and an hour after a failure.
	minWait, retryWait = 24 * time.Hour, time.Hour
	// tick is how often it is asked whether an account wants the prices: one that turns the
	// estimates on has them soon.
	tick = 10 * time.Second
)

// rateOf names the country whose rows give the rate of each currency.
var rateOf = map[string]string{"SEK": "SE", "DKK": "DK", "PLN": "PL", "CZK": "CZ", "RON": "RO"}

// row is a week of the bulletin, by country: euros per litre, and per unit of its currency.
type row struct {
	week                 time.Time
	petrol, diesel, rate map[string]float64
}

// Accounts tells whether any account wants the prices.
type Accounts interface {
	FuelPricesWanted(ctx context.Context) (bool, error)
}

// Bulletin reads the bulletin and keeps it.
type Bulletin struct {
	url      string
	accounts Accounts
	hc       *http.Client
	clk      clock.Clock
	log      *slog.Logger
	next     time.Time // of the next read

	mu   sync.RWMutex
	rows []row // by week
}

// New creates the reader. hc must have a timeout.
func New(url string, accounts Accounts, hc *http.Client, clk clock.Clock, log *slog.Logger) *Bulletin {
	return &Bulletin{url: url, accounts: accounts, hc: hc, clk: clk, log: log}
}

// Run reads the bulletin once an account wants the prices, then as each week comes out,
// until ctx ends.
func (b *Bulletin) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		b.once(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// once reads the bulletin if it is due and wanted. A failure is logged, and what was read
// before kept.
func (b *Bulletin) once(ctx context.Context) {
	now := b.clk.Now()
	if now.Before(b.next) {
		return
	}
	wanted, err := b.accounts.FuelPricesWanted(ctx)
	if err == nil && !wanted {
		return
	}
	if err == nil {
		err = b.read(ctx)
	}
	b.next = now.Add(retryWait)
	switch {
	case err == nil:
		b.next = b.due(now)
	case ctx.Err() == nil:
		b.log.WarnContext(ctx, "the average fuel prices cannot be read", "error", err)
	}
}

// due is when the week after the latest read should be out.
func (b *Bulletin) due(now time.Time) time.Time {
	next, soonest := b.latest().Add(week+published), now.Add(minWait)
	if next.Before(soonest) {
		return soonest
	}
	return next
}

// latest is the latest week read, zero before any.
func (b *Bulletin) latest() time.Time {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if len(b.rows) == 0 {
		return time.Time{}
	}
	return b.rows[len(b.rows)-1].week
}

// read reads the bulletin once.
func (b *Bulletin) read(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.url, http.NoBody)
	if err != nil {
		return fmt.Errorf("oil bulletin: %w", err)
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := b.hc.Do(req)
	if err != nil {
		return fmt.Errorf("oil bulletin: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("oil bulletin: status %d", resp.StatusCode)
	}
	file, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	switch {
	case err != nil:
		return fmt.Errorf("oil bulletin: %w", err)
	case len(file) > maxBody:
		return errors.New("oil bulletin: larger than expected")
	}
	rows, err := parse(file)
	if err != nil {
		return fmt.Errorf("oil bulletin: %w", err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rows = rows
	return nil
}

// Average implements api.FuelPrices, from the prices and the rate of the very week of at:
// another week's would be no estimate of that one.
func (b *Bulletin) Average(country string, kind core.FuelKind, currency string, at time.Time) (core.FuelAverage, core.EstimateGap) {
	rate, known := rateOf[currency]
	switch {
	case !known && currency != "EUR":
		return core.FuelAverage{}, core.GapCurrency
	case !slices.Contains(core.FuelCountries(), country):
		return core.FuelAverage{}, core.GapPrice
	}
	monday := core.WeekOf(at)
	if monday.After(b.latest()) {
		return core.FuelAverage{}, core.GapPending
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	i, ok := slices.BinarySearchFunc(b.rows, monday, func(r row, w time.Time) int { return core.WeekOf(r.week).Compare(w) })
	if !ok {
		return core.FuelAverage{}, core.GapPrice
	}
	r := b.rows[i]
	price, perUnit := r.petrol[country], 1.0
	if kind == core.Diesel {
		price = r.diesel[country]
	}
	if currency != "EUR" {
		perUnit = r.rate[rate]
	}
	if price <= 0 || perUnit <= 0 {
		return core.FuelAverage{}, core.GapPrice
	}
	return core.FuelAverage{Week: monday, PerLitre: price / perUnit}, ""
}
