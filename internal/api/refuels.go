package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/core"
)

// ErrRefuelHasCost tells that the refuel already has an entered cost.
var ErrRefuelHasCost = errors.New("the refuel already has an entered cost")

// RefuelHistory are all the refuels of a vehicle, oldest first (core.Refuel.Dated), read
// with what their costs depend on from one snapshot of the database. Costs[i] is the
// entered cost Refuels[i] takes, and Orphans those none does.
type RefuelHistory struct {
	Refuels  []core.Refuel
	Costs    []core.Value[core.RefuelCost]
	Orphans  []core.RefuelCost
	Currency core.Value[core.Currency]
	Places   []core.Place
	// Estimates is what the account chose of them and, with them on, Countries[i] the
	// country corrected for Refuels[i], empty for none.
	Estimates core.FuelEstimates
	Countries []string
}

// EnteredRefuelCost is an entered cost as stored, with what names it apart from its refuel.
type EnteredRefuelCost struct {
	ID        string
	VehicleID string
	EnteredAt time.Time
	core.RefuelCost
}

// Refuels reads the refuels of the account's vehicles and writes their entered costs.
// Every method is restricted to the account: another account's are not found.
type Refuels interface {
	Refuels(ctx context.Context, accountID, vehicleID string) (RefuelHistory, error)
	// SetRefuelCost enters the cost of the vehicle's refuel detected at
	// e.RefuelDetectedAt, replacing the one it takes; ErrNotFound without such a refuel.
	SetRefuelCost(ctx context.Context, accountID, vehicleID string, e core.RefuelCost) error
	// DeleteRefuelCost deletes the entered cost the refuel takes; ErrNotFound without
	// such a refuel, or if it takes none.
	DeleteRefuelCost(ctx context.Context, accountID, vehicleID string, detectedAt time.Time) error
	// SetRefuelCountry corrects the country of the refuel, or with an empty country gives it
	// back its own; ErrNotFound without such a refuel.
	SetRefuelCountry(ctx context.Context, accountID, vehicleID string, detectedAt time.Time, country string) error
	// OrphanRefuelCosts are the entered costs no refuel takes, newest first.
	OrphanRefuelCosts(ctx context.Context, accountID string) ([]EnteredRefuelCost, error)
	// AttachRefuelCost attaches an entered cost to the refuel; ErrNotFound without such a
	// cost or refuel, ErrRefuelHasCost if the refuel takes another cost already.
	AttachRefuelCost(ctx context.Context, accountID, costID, vehicleID string, detectedAt time.Time) error
	// DeleteEnteredRefuelCost deletes an entered cost by its ID; ErrNotFound without it.
	DeleteEnteredRefuelCost(ctx context.Context, accountID, costID string) error
}

type refuelCostJSON struct {
	Currency    currencyCodeJSON `json:"currency" doc:"The account's currency, the unit of amount_minor."`
	AmountMinor int64            `json:"amount_minor" minimum:"0" doc:"What was paid, in minor units of the currency (cents)."`
	Litres      *float64         `json:"litres" doc:"The litres entered with the cost, as read on the receipt; null if none were."`
	Note        *string          `json:"note" doc:"null without a note."`
}

type refuelJSON struct {
	ID            string                   `json:"id" doc:"Identifies the refuel for its vehicle: its detection time, to the microsecond, which a rebuild of the derived data keeps as long as the same reading reveals it. Treat it as opaque." example:"2026-12-24T12:25:54.000000Z"`
	DetectedAt    time.Time                `json:"detected_at" pattern:"Z$" doc:"The first reading of the risen level."`
	Sources       []string                 `json:"sources" nullable:"false" minItems:"1" doc:"Where the refuel comes from, as an event's." example:"[\"volvo\"]"`
	Filled        boundsJSON               `json:"filled" doc:"When the tank was filled: between two readings, never collapsed into a single time. Those the range on the fuel jumped between when they tell it, else those the level rose between, which may be several stops apart: the vehicle can tell its new level a drive late."`
	LevelBeforeL  float64                  `json:"level_before_l" minimum:"0" doc:"The tank's level before, in litres."`
	LevelAfterL   float64                  `json:"level_after_l" minimum:"0" doc:"The first level read after."`
	BurnedL       *float64                 `json:"burned_l" minimum:"0" doc:"What the vehicle burned between those two levels, by its trip meter; null when it does not tell it."`
	Litres        float64                  `json:"litres" exclusiveMinimum:"0" doc:"An estimate of what was put in: level_after_l − level_before_l + burned_l, good to a litre or two as the gauge is. The receipt's litres are in cost."`
	OdometerKm    *float64                 `json:"odometer_km"`
	Position      null[positionJSON]       `json:"position" doc:"Where the tank was filled. null when the vehicle drove between the bounds of filled: nothing tells at which stop it was."`
	Place         null[placeRefJSON]       `json:"place" doc:"The account's nearest place whose circle holds position; null without a position, and outside every place."`
	Address       *string                  `json:"address" doc:"The street and town of position, from the instance's reverse geocoder, outside every place, as a charge's."`
	AddressSource null[addressSourceJSON]  `json:"address_source" doc:"The data the geocoder found address in, whose credit goes with it; null with address."`
	Cost          null[refuelCostJSON]     `json:"cost" doc:"What the user entered as paid for the refuel; null until then, and without the account's currency."`
	Country       null[refuelCountryJSON]  `json:"country" doc:"The country whose average price the refuel takes. null when nothing tells it (yet: estimate_gap), and while the account has the estimates off (settings.fuel_estimates)."`
	Estimate      null[refuelEstimateJSON] `json:"estimate" doc:"What the refuel cost by estimate while cost is null, computed by Runsten from the average pump price of country over the week. Never in place of an entered cost. null with a cost, when estimate_gap tells why, without the account's currency, and while the account has the estimates off."`
	EstimateGap   null[estimateGapJSON]    `json:"estimate_gap" doc:"Why there is no estimate, when one was to be. pending: its address, hence its country, or the week's average prices are still to come, and the estimate comes with them. no_currency: no average is known in the account's currency (settings.fuel_estimates.currencies). no_country: nothing tells the country. no_price: no average is known for its country, its fuel or its week."`
}

// refuelsOf converts the refuels at the indexes of h, in their order.
func (s *Server) refuelsOf(ctx context.Context, h RefuelHistory, v Vehicle, indexes []int) ([]refuelJSON, error) {
	kind, err := s.fuelKind(ctx, v, h)
	if err != nil {
		return nil, err
	}
	book := s.refuelAddresses(ctx, h, indexes)
	priced := s.priceRefuels(h, kind, book, indexes)
	out := make([]refuelJSON, len(indexes))
	for i, k := range indexes {
		r := h.Refuels[k]
		address := book.of(r.Position)
		out[i] = refuelJSON{
			ID: r.DetectedAt.UTC().Format(idFormat), DetectedAt: r.DetectedAt, Sources: append([]string{}, r.Sources...),
			Filled: boundsJSON(r.Filled), LevelBeforeL: r.LevelBeforeL, LevelAfterL: r.LevelAfterL,
			BurnedL: opt(r.BurnedL, same), Litres: r.Litres(), OdometerKm: opt(r.OdometerKm, same),
			Position: nullOf(r.Position, positionOf), Place: placeAt(r.Position, h.Places),
			Address: address, AddressSource: book.sourceOf(r.Position, address), Country: priced[i].country,
			Estimate: nullOf(priced[i].estimate, func(e core.RefuelEstimate) refuelEstimateJSON {
				return refuelEstimateOf(e, kind.V, h.Currency.V)
			}),
		}
		if g := priced[i].gap; g != "" {
			out[i].EstimateGap = known(estimateGapJSON(g))
		}
		if c := h.Costs[k]; c.OK && h.Currency.OK {
			out[i].Cost = known(refuelCostJSON{
				Currency: currencyCodeJSON(h.Currency.V.Code), AmountMinor: c.V.AmountMinor,
				Litres: opt(c.V.Litres, same), Note: noteOf(c.V.Note),
			})
		}
	}
	return out, nil
}

func noteOf(note string) *string {
	if note == "" {
		return nil
	}
	return &note
}

// refuelHistory reads the refuels of a vehicle, and the account's limits: without the
// costs, none is known nor estimated.
func (s *Server) refuelHistory(ctx context.Context, vehicleID string) (RefuelHistory, AccountLimits, error) {
	acc := sessionFrom(ctx).AccountID
	l, err := s.limitsOf(ctx, acc)
	if err != nil {
		return RefuelHistory{}, l, err
	}
	h, err := s.Refuels.Refuels(ctx, acc, vehicleID)
	if err != nil {
		return h, l, s.internal("refuels not read", err)
	}
	if l.NoCosts {
		h.Costs, h.Orphans, h.Estimates = make([]core.Value[core.RefuelCost], len(h.Refuels)), nil, core.FuelEstimates{}
	}
	return h, l, nil
}

func refuelKey(r core.Refuel) EventKey {
	return EventKey{Dated: r.Dated(), DetectedAt: r.DetectedAt}
}

// compare orders the keys of derived events, oldest first.
func (k EventKey) compare(o EventKey) int {
	if c := k.Dated.Compare(o.Dated); c != 0 {
		return c
	}
	return k.DetectedAt.Compare(o.DetectedAt)
}

// listRefuels is listEvents of the refuels: a vehicle has few enough for its whole
// history to be read, and paged here.
func (s *Server) listRefuels(ctx context.Context, in *listInput) (*body[page[refuelJSON]], error) {
	var h RefuelHistory
	return listEvents(ctx, s, in, func(_ string, v Vehicle, q EventQuery) ([]int, error) {
		var err error
		if h, _, err = s.refuelHistory(ctx, v.ID); err != nil {
			return nil, err
		}
		var out []int
		for i, r := range slices.Backward(h.Refuels) {
			switch {
			case !q.To.IsZero() && !r.Filled.After.Before(q.To),
				!r.Filled.Before.After(q.From) && r.Dated().Before(q.From),
				q.After != nil && refuelKey(r).compare(*q.After) >= 0:
				continue
			}
			if out = append(out, i); len(out) == q.Limit {
				break
			}
		}
		return out, nil
	}, func(i int) EventKey { return refuelKey(h.Refuels[i]) }, func(page []int, v Vehicle, _ AccountLimits) ([]refuelJSON, error) {
		return s.refuelsOf(ctx, h, v, page)
	})
}

// refuelTime reads the ID of a refuel.
func refuelTime(id string) (time.Time, error) {
	ref, err := eventRef(id, "refuel")
	if err != nil || ref.Source != "" {
		return time.Time{}, apiError(http.StatusNotFound, codeNotFound, "no such refuel")
	}
	return ref.DetectedAt, nil
}

// findRefuel finds the vehicle's refuel detected at at in its history, by its index there:
// one that the account's history hides is not found, and is not to be written to either.
func (s *Server) findRefuel(ctx context.Context, vehicleID string, at time.Time) (RefuelHistory, int, error) {
	h, l, err := s.refuelHistory(ctx, vehicleID)
	if err != nil {
		return h, -1, err
	}
	i := slices.IndexFunc(h.Refuels, func(r core.Refuel) bool { return r.DetectedAt.Equal(at) })
	if i < 0 || l.hides(h.Refuels[i].Filled, h.Refuels[i].Filled) {
		return h, -1, apiError(http.StatusNotFound, codeNotFound, "no such refuel")
	}
	return h, i, nil
}

// refuelAt answers the vehicle's refuel detected at at.
func (s *Server) refuelAt(ctx context.Context, v Vehicle, at time.Time) (*body[refuelJSON], error) {
	h, i, err := s.findRefuel(ctx, v.ID, at)
	if err != nil {
		return nil, err
	}
	out, err := s.refuelsOf(ctx, h, v, []int{i})
	if err != nil {
		return nil, err
	}
	return respond(out[0]), nil
}

func (s *Server) getRefuel(ctx context.Context, in *eventInput) (*body[refuelJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	at, err := refuelTime(in.ID)
	if err != nil {
		return nil, err
	}
	return s.refuelAt(ctx, v, at)
}

// enteredRefuelCostJSON is the body of a refuel's entered cost.
type enteredRefuelCostJSON struct {
	AmountMinor int64    `json:"amount_minor" minimum:"0" maximum:"1000000000" doc:"What was paid, in minor units of the account's currency (cents), taxes included. 0 is free: a true zero, not an unknown cost."`
	Litres      *float64 `json:"litres" exclusiveMinimum:"0" maximum:"500" doc:"The litres, as read on the receipt; null if not known."`
	Note        *string  `json:"note" maxLength:"500" doc:"Free text, such as the station, shown to the user only. null or empty for none."`
}

type refuelCostInput struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	ID      string `path:"id" doc:"The refuel ID. Any RFC 3339 form of its detection time is accepted too." example:"2026-12-24T12:25:54.000000Z"`
	Body    enteredRefuelCostJSON
}

func (s *Server) putRefuelCost(ctx context.Context, in *refuelCostInput) (*body[refuelJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	at, err := refuelTime(in.ID)
	if err != nil {
		return nil, err
	}
	if _, _, err := s.findRefuel(ctx, v.ID, at); err != nil {
		return nil, err
	}
	e := core.RefuelCost{RefuelDetectedAt: at, AmountMinor: in.Body.AmountMinor}
	if in.Body.Litres != nil {
		e.Litres = core.Value[float64]{V: *in.Body.Litres, OK: true}
	}
	if in.Body.Note != nil {
		e.Note = *in.Body.Note
	}
	if err := s.Refuels.SetRefuelCost(ctx, sessionFrom(ctx).AccountID, v.ID, e); err != nil {
		return nil, s.refuelCostError("refuel cost not entered", "no such refuel", err)
	}
	return s.refuelAt(ctx, v, at)
}

type refuelCostDelete struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	ID      string `path:"id" doc:"The refuel ID." example:"2026-12-24T12:25:54.000000Z"`
}

func (s *Server) deleteRefuelCost(ctx context.Context, in *refuelCostDelete) (*struct{}, error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	at, err := refuelTime(in.ID)
	if err != nil {
		return nil, err
	}
	if _, _, err := s.findRefuel(ctx, v.ID, at); err != nil {
		return nil, err
	}
	if err := s.Refuels.DeleteRefuelCost(ctx, sessionFrom(ctx).AccountID, v.ID, at); err != nil {
		return nil, s.refuelCostError("refuel cost not deleted", "no such refuel, or it has no entered cost", err)
	}
	return &struct{}{}, nil
}

type refuelOrphanJSON struct {
	ID          string                 `json:"id" format:"uuid"`
	VehicleID   string                 `json:"vehicle_id" format:"uuid"`
	EnteredAt   time.Time              `json:"entered_at" pattern:"Z$" doc:"When the cost was entered, or last entered again."`
	Window      boundsJSON             `json:"window" doc:"From filled.after to detected_at of its refuel when the cost was entered. Since then, a rebuild of the derived data changed the refuels: none is at its detection time, and none or several overlap this window."`
	AmountMinor int64                  `json:"amount_minor" minimum:"0" doc:"What was paid, in minor units of the account's currency."`
	Currency    null[currencyCodeJSON] `json:"currency" doc:"The account's currency; null until it is set."`
	Litres      *float64               `json:"litres" doc:"The litres entered with the cost; null if none were."`
	Note        *string                `json:"note" doc:"null without a note."`
}

type refuelOrphanListJSON struct {
	Items []refuelOrphanJSON `json:"items" nullable:"false"`
}

func (s *Server) listRefuelOrphans(ctx context.Context, _ *struct{}) (*body[refuelOrphanListJSON], error) {
	acc := sessionFrom(ctx).AccountID
	// Two reads, as listOrphans.
	c, err := s.Settings.Currency(ctx, acc)
	if err != nil {
		return nil, s.internal("currency not read", err)
	}
	orphans, err := s.Refuels.OrphanRefuelCosts(ctx, acc)
	if err != nil {
		return nil, s.internal("orphaned refuel costs not read", err)
	}
	out := refuelOrphanListJSON{Items: []refuelOrphanJSON{}}
	for _, o := range orphans {
		out.Items = append(out.Items, refuelOrphanJSON{
			ID: o.ID, VehicleID: o.VehicleID, EnteredAt: o.EnteredAt,
			Window: boundsJSON{After: o.WindowAfter, Before: o.WindowBefore}, AmountMinor: o.AmountMinor,
			Currency: nullOf(c, func(c core.Currency) currencyCodeJSON { return currencyCodeJSON(c.Code) }),
			Litres:   opt(o.Litres, same), Note: noteOf(o.Note),
		})
	}
	return respond(out), nil
}

type attachRefuelJSON struct {
	Vehicle string `json:"vehicle" doc:"The ID of the vehicle of the refuel."`
	Refuel  string `json:"refuel" doc:"The ID of the refuel, which takes the cost from now on." example:"2026-12-24T12:25:54.000000Z"`
}

type attachRefuelInput struct {
	ID   string `path:"id" doc:"The entered cost's ID."`
	Body attachRefuelJSON
}

func (s *Server) attachRefuelOrphan(ctx context.Context, in *attachRefuelInput) (*body[refuelJSON], error) {
	if !uuidPattern.MatchString(in.ID) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such entered cost")
	}
	v, err := s.accountVehicle(ctx, in.Body.Vehicle)
	if err != nil {
		return nil, err
	}
	at, err := refuelTime(in.Body.Refuel)
	if err != nil {
		return nil, err
	}
	if _, _, err := s.findRefuel(ctx, v.ID, at); err != nil {
		return nil, err
	}
	if err := s.Refuels.AttachRefuelCost(ctx, sessionFrom(ctx).AccountID, in.ID, v.ID, at); err != nil {
		return nil, s.refuelCostError("refuel cost not attached", "no such entered cost or refuel", err)
	}
	return s.refuelAt(ctx, v, at)
}

func (s *Server) deleteRefuelOrphan(ctx context.Context, in *orphanInput) (*struct{}, error) {
	if !uuidPattern.MatchString(in.ID) {
		return nil, apiError(http.StatusNotFound, codeNotFound, "no such entered cost")
	}
	if err := s.Refuels.DeleteEnteredRefuelCost(ctx, sessionFrom(ctx).AccountID, in.ID); err != nil {
		return nil, s.refuelCostError("refuel cost not deleted", "no such entered cost", err)
	}
	return &struct{}{}, nil
}

// refuelCostError maps the refusals of the store to the contract.
func (s *Server) refuelCostError(msg, notFound string, err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return apiError(http.StatusNotFound, codeNotFound, notFound)
	case errors.Is(err, ErrRefuelHasCost):
		return apiError(http.StatusConflict, codeRefuelHasCost, "the refuel already has an entered cost")
	}
	return s.internal(msg, err)
}

// registerRefuels registers the refuels and their entered costs.
func (s *Server) registerRefuels(api huma.API) {
	const (
		errRefuel = "`not_found`: no such vehicle in the account, or no such refuel for it (or one the account's history hides)."
		errOrphan = "`not_found`: no such entered cost in the account, or no such vehicle or refuel (or one the account's history hides)."
		forbidden = errCrossOrigin + " " + errFeature
	)
	costs := huma.Middlewares{s.requireCosts}
	jsonBody := huma.Middlewares{s.requireJSON, s.requireCosts}
	write := func(more map[int]string) map[int]string {
		errs := writeErrors(more)
		errs[http.StatusForbidden] = forbidden
		return errs
	}
	deleted := func(notFound string) map[int]string {
		return map[int]string{
			http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: forbidden, http.StatusNotFound: notFound,
			http.StatusInternalServerError: errInternal,
		}
	}

	huma.Register(api, s.operation(huma.Operation{
		OperationID: "listRefuels", Method: http.MethodGet, Path: "/vehicles/{vehicle}/refuels", Tags: []string{"events"},
		Summary: "The refuels of a plug-in hybrid",
		Description: "Each rise of the tank's level by a refuel, newest first by `filled.before`; [] for a vehicle without " +
			"a tank. Derived from the readings, as the trips and charges. A refuel of less than 5 litres is not told from " +
			"the gauge's own variations, and is missed. `from` and `to` select them by `filled`, as an event by its start and end.",
	}, "A page of refuels, newest first.", map[int]string{
		http.StatusBadRequest: errParameter, http.StatusUnauthorized: errUnauthorized, http.StatusNotFound: errVehicle,
		http.StatusInternalServerError: errInternal,
	}), s.listRefuels)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "getRefuel", Method: http.MethodGet, Path: "/vehicles/{vehicle}/refuels/{id}", Tags: []string{"events"},
		Summary: "A refuel", Description: "The same object as the item of the list.",
	}, "The refuel.", map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusNotFound: errRefuel, http.StatusInternalServerError: errInternal,
	}), s.getRefuel)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "putRefuelCost", Method: http.MethodPut, Path: "/vehicles/{vehicle}/refuels/{id}/cost", Tags: []string{"costs"},
		Summary: "Enter the cost of a refuel",
		Description: "What was paid for the refuel, as on a receipt. Entered again, it replaces the previous one. It is not " +
			"derived data: a rebuild keeps it, and finds its refuel again as a charge's entered cost does its charge; when it " +
			"cannot, the cost is listed in `GET /refuel-costs/orphans`. Accepted without a currency: the refuel's `cost` stays " +
			"`null` until the account's currency is set.",
		Middlewares: jsonBody,
	}, "The refuel, with its entered cost.", write(map[int]string{http.StatusNotFound: errRefuel})), s.putRefuelCost)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "deleteRefuelCost", Method: http.MethodDelete, Path: "/vehicles/{vehicle}/refuels/{id}/cost", Tags: []string{"costs"},
		Summary: "Delete the entered cost of a refuel", Description: "The refuel's cost is unknown again.",
		DefaultStatus: http.StatusNoContent, Middlewares: costs,
	}, "Deleted.", deleted("`not_found`: no such vehicle in the account, no such refuel for it (or one the account's history hides), or the refuel has no entered cost.")),
		s.deleteRefuelCost)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "putRefuelCountry", Method: http.MethodPut, Path: "/vehicles/{vehicle}/refuels/{id}/country", Tags: []string{"costs"},
		Summary: "Correct the country of a refuel",
		Description: "The country whose average price the refuel's estimate takes, before the one of its address and the " +
			"account's default. Kept as an entered cost is: a rebuild of the derived data finds the refuel again.",
		Middlewares: jsonBody,
	}, "The refuel, with its country.", write(map[int]string{http.StatusNotFound: errRefuel})), s.putRefuelCountry)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "deleteRefuelCountry", Method: http.MethodDelete, Path: "/vehicles/{vehicle}/refuels/{id}/country", Tags: []string{"costs"},
		Summary: "Give a refuel back its own country", Description: "That of its address, else the account's default. Accepted when none was corrected.",
		DefaultStatus: http.StatusNoContent, Middlewares: costs,
	}, "Deleted.", deleted(errRefuel)), s.deleteRefuelCountry)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "listOrphanedRefuelCosts", Method: http.MethodGet, Path: "/refuel-costs/orphans", Tags: []string{"costs"},
		Summary: "The entered costs no refuel takes",
		Description: "As `GET /charge-costs/orphans`, for the refuels: attach each to a refuel, or delete it. The statistics " +
			"show them apart. Newest first, by `window.after`.",
		Middlewares: costs,
	}, "Every orphaned refuel cost of the account.", map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errFeature, http.StatusInternalServerError: errInternal,
	}), s.listRefuelOrphans)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "attachOrphanedRefuelCost", Method: http.MethodPut, Path: "/refuel-costs/orphans/{id}/refuel", Tags: []string{"costs"},
		Summary: "Attach an entered cost to a refuel", Description: "The refuel, of any vehicle of the account, takes the cost.",
		Middlewares: jsonBody,
	}, "The refuel, with the cost.", write(map[int]string{
		http.StatusNotFound: errOrphan,
		http.StatusConflict: "`refuel_has_cost`: the refuel already takes another entered cost; delete that one first.",
	})), s.attachRefuelOrphan)
	huma.Register(api, s.operation(huma.Operation{
		OperationID: "deleteOrphanedRefuelCost", Method: http.MethodDelete, Path: "/refuel-costs/orphans/{id}", Tags: []string{"costs"},
		Summary: "Delete an entered refuel cost", Description: "An orphaned one most often; one that a refuel takes is deleted too.",
		DefaultStatus: http.StatusNoContent, Middlewares: costs,
	}, "Deleted.", deleted("`not_found`: no such entered cost in the account.")), s.deleteRefuelOrphan)
}
