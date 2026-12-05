package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/core"
)

// Readings reads the energy states a vehicle gave over a window, and whether it slept.
type Readings interface {
	// Readings returns the records of the vehicle's energy state read within [from, to],
	// oldest first, at most limit of them.
	Readings(ctx context.Context, accountID, vehicleID string, from, to time.Time, limit int) ([]core.Record, error)
	// SleepReadings returns the records telling whether the vehicle sleeps read within
	// [from, to], oldest first, at most limit of them: none for a source that does not
	// tell it.
	SleepReadings(ctx context.Context, accountID, vehicleID string, from, to time.Time, limit int) ([]core.Record, error)
	// ClimateReadings returns the records telling whether the climate runs read within
	// the intervals, oldest first, at most limit of them: none for a source that does not
	// tell it.
	ClimateReadings(ctx context.Context, accountID, vehicleID string, intervals []core.Interval, limit int) ([]core.Record, error)
	// CurrentIn returns, for each interval, the vehicle's latest known values within it:
	// from the latest response of each endpoint read in it.
	CurrentIn(ctx context.Context, accountID, vehicleID string, intervals []core.Interval) ([]core.Current, error)
}

const (
	// maxSeriesWindow bounds the window of a series: the last seven days, or a charge.
	maxSeriesWindow = 7 * 24 * time.Hour
	// maxSeriesResponses bounds the responses of a window: a week read every minute is
	// 10,080, so only a collector reading faster than it ever does reaches it.
	maxSeriesResponses = 20_000
	// seriesGap is the longest time between two responses that a run joins: longer than
	// the slowest regular read, one an hour (assumption: an account read every hour, no
	// slower). Beyond it, nothing was read in between, and the line breaks.
	seriesGap = 90 * time.Minute
)

type seriesInput struct {
	Vehicle string    `path:"vehicle" doc:"The vehicle ID."`
	From    time.Time `query:"from" required:"true" doc:"The start of the window [from, to], included." example:"2026-09-28T18:20:00Z"`
	To      time.Time `query:"to" doc:"The end of the window, included; it must come after from, at most 7 days later. Without it, now." example:"2026-09-28T21:56:00Z"`
}

// seriesReadingJSON is the energy state as one response gave it, at one instant.
type seriesReadingJSON struct {
	At     time.Time `json:"at" pattern:"Z$" doc:"When it was read: the response's fetched_at, or the latest time it was read again unchanged; a response read before from or again after to gives its value at that edge, which it held all along. A source that may keep returning the vehicle's last send while it drives unseen (Pleos: Hyundai, Kia, Genesis) gives it read again only up to where a trip may have begun: past it, the response tells nothing of the vehicle."`
	SoCPct *float64  `json:"soc_pct" doc:"State of charge, in %; null when the response lacked it."`
	PowerW *float64  `json:"power_w" doc:"Charging power, in W; null when the response lacked it."`
	// The vehicle's own forecast, as in the state.
	RangeKm *float64 `json:"range_km" doc:"Remaining electric range; null when the response lacked it."`
}

// seriesRunJSON is readings with nothing missed between them.
type seriesRunJSON struct {
	Readings []seriesReadingJSON `json:"readings" nullable:"false" minItems:"1" doc:"Oldest first, at most 90 minutes between two responses: a line joins them."`
}

// seriesSleepJSON is a stretch of time the vehicle was read in one sleep state.
type seriesSleepJSON struct {
	From  time.Time `json:"from" pattern:"Z$" doc:"The first reading of the state in the window, or from when read before it."`
	To    time.Time `json:"to" pattern:"Z$" doc:"The last reading of the state in the window, or to when read again after it."`
	State sleepJSON `json:"state" doc:"awake, asleep, or offline: out of reach, asleep or without a network."`
}

type seriesJSON struct {
	From time.Time `json:"from" pattern:"Z$" doc:"The start of the window: the one asked for, or the start of the history the account sees when later."`
	To   time.Time `json:"to" pattern:"Z$"`
	// Runs rather than nulls between the readings: a gap has no time of its own.
	Runs []seriesRunJSON `json:"runs" nullable:"false" doc:"The readings, oldest first, in runs: a new run starts where more than 90 minutes separate two responses, nothing being read in between. A line joins the readings of a run and breaks between two runs. [] when nothing was read in the window."`
	// A vehicle asleep is not read: its stretches asleep fall between the runs.
	Sleep []seriesSleepJSON `json:"sleep" nullable:"false" doc:"Whether the vehicle was awake, asleep or offline, oldest first, for a source that tells it (Tesla): each stretch from the first reading of its state to the last, two readings of one state no more than 90 minutes apart joined. Nothing was read between two stretches. [] for the other sources, when nothing was read, or past 20,000 responses."`
}

func seriesReadingOf(r core.Reading) seriesReadingJSON {
	return seriesReadingJSON{At: r.At, SoCPct: opt(r.SoC, same), PowerW: opt(r.PowerW, same), RangeKm: opt(r.RangeKm, same)}
}

// getSeries reads the energy states of a window: the readings themselves, never a value
// between two of them.
func (s *Server) getSeries(ctx context.Context, in *seriesInput) (*body[seriesJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	from, to := in.From.UTC(), in.To.UTC()
	if in.To.IsZero() {
		to = s.Clock.Now().UTC()
	}
	switch {
	case !from.Before(to):
		return nil, apiError(http.StatusBadRequest, codeInvalidParameter, "from must be before to")
	case to.Sub(from) > maxSeriesWindow:
		return nil, apiError(http.StatusBadRequest, codeInvalidParameter, "to: at most 7 days after from")
	}
	// The history the account does not see is not read either.
	l, err := s.limitsOf(ctx, sessionFrom(ctx).AccountID)
	if err != nil {
		return nil, err
	}
	from = later(from, l.HistoryFrom)
	out := seriesJSON{From: from, To: to, Runs: []seriesRunJSON{}, Sleep: []seriesSleepJSON{}}
	if !from.Before(to) {
		out.From = to
		return respond(out), nil
	}
	records, err := s.Readings.Readings(ctx, sessionFrom(ctx).AccountID, v.ID, from, to, maxSeriesResponses+1)
	if err != nil {
		return nil, s.internal("readings not read", err)
	}
	if len(records) > maxSeriesResponses {
		return nil, apiError(http.StatusBadRequest, codeInvalidParameter,
			"from: more than "+strconv.Itoa(maxSeriesResponses)+" responses in the window, ask a shorter one")
	}
	drives, err := s.drives(ctx, v.ID, records, to)
	if err != nil {
		return nil, s.internal("trips not read", err)
	}
	for _, run := range core.Runs(records, from, to, seriesGap, drives) {
		readings := make([]seriesReadingJSON, len(run))
		for i, r := range run {
			readings[i] = seriesReadingOf(r)
		}
		out.Runs = append(out.Runs, seriesRunJSON{Readings: readings})
	}
	sleep, err := s.Readings.SleepReadings(ctx, sessionFrom(ctx).AccountID, v.ID, from, to, maxSeriesResponses+1)
	if err != nil {
		return nil, s.internal("sleep states not read", err)
	}
	// Beyond, the sleep is unknown rather than the readings refused: they are what the
	// window asks.
	if len(sleep) <= maxSeriesResponses {
		for _, st := range core.SleepStretches(core.SleepSpans(sleep), from, to, seriesGap) {
			out.Sleep = append(out.Sleep, seriesSleepJSON{From: st.From, To: st.To, State: text[core.SleepState, sleepJSON](st.State)})
		}
	}
	return respond(out), nil
}

// drives returns the spans the vehicle may have driven in across the records of a source
// that may freeze, up to to: its trips, from their earliest start to their latest end,
// which such a record's value stops at (core.Runs). None to read without such a record.
func (s *Server) drives(ctx context.Context, vehicleID string, records []core.Record, to time.Time) ([]core.Interval, error) {
	var since time.Time
	for _, r := range records {
		if r.MayFreeze && (since.IsZero() || r.FetchedAt.Before(since)) {
			since = r.FetchedAt
		}
	}
	if since.IsZero() {
		return nil, nil
	}
	trips, err := s.Reader.ListTrips(ctx, sessionFrom(ctx).AccountID, vehicleID, EventQuery{From: since, To: to})
	if err != nil {
		return nil, err //nolint:wrapcheck // logged by the caller, never shown
	}
	out := make([]core.Interval, len(trips))
	for i, t := range trips {
		out[i] = core.Interval{From: t.Start.After, To: t.End.Before}
	}
	return out, nil
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// registerSeries registers the readings of a vehicle over a window.
func (s *Server) registerSeries(api huma.API) {
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "getVehicleSeries", Method: http.MethodGet, Path: "/vehicles/{vehicle}/series", Tags: []string{"vehicles"},
		Summary: "The energy states of a vehicle over a window",
		Description: "The state of charge, charging power and range as the vehicle gave them within `[from, to]`, " +
			"both included: a charge's bounds are reading times. A stored response is two readings, when it was " +
			"fetched and the latest time it was read again unchanged; nothing is known between two responses, and " +
			"nothing is interpolated. The readings come in runs, a new one where more than 90 minutes separate two " +
			"responses. How close they are follows how often the vehicle was read: every minute while it drives or " +
			"charges, less often parked, or every hour for an account read so. At most 7 days, and 20,000 " +
			"responses; the history the account does not see is left out, as from the lists. For a source that " +
			"tells it (Tesla), whether the vehicle was awake, asleep or offline over the window: asleep, it is " +
			"not read, so those stretches fall between the runs.",
	}, "The readings.", map[int]string{
		http.StatusBadRequest: "`invalid_parameter`: `from` or `to`, a window over 7 days, or more than 20,000 " +
			"responses in it; the message names the parameter.",
		http.StatusUnauthorized: errUnauthorized, http.StatusNotFound: errVehicle, http.StatusInternalServerError: errInternal,
	}), s.getSeries)
}
