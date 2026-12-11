package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"runsten/internal/auth"
	"runsten/internal/core"
)

// ChargePlaces writes the places the user set the account's charges at by hand. The
// store reads them with the charges (core.Charge.PlaceMark). Every method is restricted
// to the account: another account's charge or place is not found.
type ChargePlaces interface {
	// SetChargePlace sets the place of the vehicle's charge by hand, or, mark absent,
	// deletes the one set: the charge takes its place from its position again.
	// ErrNotFound if ref names no charge of the vehicle, or the mark a place the account
	// does not have.
	SetChargePlace(ctx context.Context, accountID, vehicleID string, ref EventRef, mark core.Value[core.PlaceMark]) error
}

// The origins of a charge's place.
const (
	placeByHand     = "hand"
	placeByPosition = "position"
)

type placeOriginJSON string

// Schema lists the origins of a charge's place.
func (placeOriginJSON) Schema(huma.Registry) *huma.Schema {
	return enumSchema(placeByHand, placeByPosition)
}

// placeOriginOf tells where the place of c, the one PlaceOf gives among places, comes
// from: set by hand (at a place, or outside every place), else its position; null at no
// place and not set by hand. A place set that places lacks is not the charge's.
func placeOriginOf(c core.Charge, place core.Place, atPlace bool) null[placeOriginJSON] {
	m := c.PlaceMark
	switch {
	case m.OK && (!m.V.PlaceID.OK || (atPlace && place.ID == m.V.PlaceID.V)):
		return known(placeOriginJSON(placeByHand))
	case atPlace:
		return known(placeOriginJSON(placeByPosition))
	}
	return null[placeOriginJSON]{}
}

type chargePlaceJSON struct {
	// Not declared as a UUID: like the IDs of the path, a malformed one is not found.
	Place *string `json:"place" doc:"The ID of one of the account's places, which the charge is at from now on whatever its position; null: outside every place." example:"8a5d2f8e-7a1c-4f3e-9a51-2b2f0d6c1e44"`
}

type chargePlaceInput struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	ID      string `path:"id" doc:"The charge ID, derived or imported. Any RFC 3339 form of a derived one's detection time is accepted too." example:"2026-09-28T18:30:00.000000Z"`
	Body    chargePlaceJSON
}

type chargePlaceDelete struct {
	Vehicle string `path:"vehicle" doc:"The vehicle ID."`
	ID      string `path:"id" doc:"The charge ID, derived or imported." example:"2026-09-28T18:30:00.000000Z"`
}

const noChargeOrPlace = "no such charge, or no such place"

// chargeRef reads the ID of a vehicle's charge and finds it, as stored: its detection
// time in any RFC 3339 form, and the history the account sees, which a charge it hides
// is not found in.
func (s *Server) chargeRef(ctx context.Context, v Vehicle, id string) (EventRef, error) {
	ref, err := eventRef(id, "charge")
	if err != nil {
		return EventRef{}, err
	}
	acc := sessionFrom(ctx).AccountID
	p, found, err := s.Reader.FindCharge(ctx, acc, v.ID, ref)
	if err != nil {
		return EventRef{}, s.internal("charge not read", err)
	}
	l, err := s.limitsOf(ctx, acc)
	if err != nil {
		return EventRef{}, err
	}
	if !found || l.hides(p.Charges[0].Start, p.Charges[0].End) {
		return EventRef{}, apiError(http.StatusNotFound, codeNotFound, "no such charge")
	}
	if c := p.Charges[0]; !c.Import.OK {
		ref = EventRef{DetectedAt: c.DetectedAt}
	}
	return ref, nil
}

func (s *Server) putChargePlace(ctx context.Context, in *chargePlaceInput) (*body[chargeJSON], error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	ref, err := s.chargeRef(ctx, v, in.ID)
	if err != nil {
		return nil, err
	}
	mark := core.Value[core.PlaceMark]{OK: true}
	if p := in.Body.Place; p != nil {
		if !uuidPattern.MatchString(*p) {
			return nil, apiError(http.StatusNotFound, codeNotFound, noChargeOrPlace)
		}
		mark.V.PlaceID = core.Value[string]{V: *p, OK: true}
	}
	if err := s.ChargePlaces.SetChargePlace(ctx, sessionFrom(ctx).AccountID, v.ID, ref, mark); err != nil {
		return nil, s.costError("charge place not set", noChargeOrPlace, err)
	}
	return s.chargeAt(ctx, v, ref)
}

func (s *Server) deleteChargePlace(ctx context.Context, in *chargePlaceDelete) (*struct{}, error) {
	v, err := s.accountVehicle(ctx, in.Vehicle)
	if err != nil {
		return nil, err
	}
	ref, err := s.chargeRef(ctx, v, in.ID)
	if err != nil {
		return nil, err
	}
	if err := s.ChargePlaces.SetChargePlace(ctx, sessionFrom(ctx).AccountID, v.ID, ref, core.Value[core.PlaceMark]{}); err != nil {
		return nil, s.costError("charge place not deleted", "no such charge", err)
	}
	return &struct{}{}, nil
}

// registerChargePlaces registers the places set by hand of the charges.
func (s *Server) registerChargePlaces(api huma.API) {
	const errCharge = "`not_found`: no such vehicle in the account, or no such charge for it (or one the account's history hides)."
	huma.Register(api, s.scopedOperation(huma.Operation{
		OperationID: "putChargePlace", Method: http.MethodPut, Path: "/vehicles/{vehicle}/charges/{id}/place", Tags: []string{"charges"},
		Summary: "Set the place of a charge",
		Description: "Sets the place of the charge by hand, one of the account's places or outside every place, when " +
			"its position put it at the wrong one: the vehicle told it late, or not at all. Its tariff, its cost and " +
			"the statistics by place (`charges_by_place`, the `place` filter) follow it, and `place_origin` is `hand`. " +
			"Set again, it replaces the previous one. It is not derived data: a rebuild keeps it, and finds its charge " +
			"again by its detection time or else by its window. A place deleted takes the charges set at it back to " +
			"their positions.",
		Middlewares: huma.Middlewares{s.requireJSON},
	}, auth.ScopePlaceCharges, "The charge, at its place.", writeErrors(map[int]string{
		http.StatusNotFound: "`not_found`: no such vehicle in the account, no such charge for it (or one the account's history hides), or no such place in the account.",
	})), s.putChargePlace)
	huma.Register(api, s.scopedOperation(huma.Operation{
		OperationID: "deleteChargePlace", Method: http.MethodDelete, Path: "/vehicles/{vehicle}/charges/{id}/place", Tags: []string{"charges"},
		Summary:       "Remove the place set for a charge",
		Description:   "The charge takes its place from its position again. Nothing to remove is no error.",
		DefaultStatus: http.StatusNoContent,
	}, auth.ScopePlaceCharges, "Removed.", map[int]string{
		http.StatusUnauthorized: errUnauthorized, http.StatusForbidden: errCrossOrigin, http.StatusNotFound: errCharge,
		http.StatusInternalServerError: errInternal,
	}), s.deleteChargePlace)
}
