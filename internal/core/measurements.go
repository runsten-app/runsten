package core

import (
	"iter"
	"math"
	"time"
)

// MeasurementKey is stable across corrections, token rotations and rebuilds.
type MeasurementKey struct {
	Source, Instance, ExternalKey string
}

// ChargingMeasurement describes delivered energy, never a period meter index.
type ChargingMeasurement struct {
	Periods          []DeliveryPeriod
	InstallationName string
	Supply           *Supply
	Overlap          bool
	MeasurementKey
	ID, Charger, PlaceID, VehicleID string
	Start, End                      time.Time
	KWh, ResolutionKWh              float64
	Coverage, Method                string
	ChosenVehicle, ChosenPlace      string
	ChosenStart, ChosenEnd          time.Time
}

// MeasurementMatch is computed on read. Only a selected observation can change
// the energy balance and the energy used to calculate a tariff.
type MeasurementMatch struct {
	agreedWindowMatches bool
	AgreedKWh           Value[float64] // equal delivered totals, but no agreement on supply
	Reason              string
	Options             []MeasurementOption
	Selected            *ChargingMeasurement
}

func (m ChargingMeasurement) overlaps(c Charge, vehicle, place string) bool {
	return (m.Method == "manual" || m.PlaceID == place || m.ChosenVehicle == vehicle && vehicle != "") && (m.VehicleID == "" || m.VehicleID == vehicle) &&
		m.Start.Before(c.End.Before) && c.Start.After.Before(m.End)
}

func (m ChargingMeasurement) covers(c Charge) bool {
	return m.Coverage == "complete" && !m.Start.Before(c.Start.After) && !m.Start.After(c.Start.Before) &&
		!m.End.Before(c.End.After) && !m.End.After(c.End.Before)
}

// MeasurementOption distinguishes a usable total from a possible link that
// needs confirmation. Partial readings can be inspected but never selected.
type MeasurementOption struct {
	Reading                     *ChargingMeasurement
	Selectable, Confirm, Chosen bool
}

// Count exact windows separately: an explicit choice can disambiguate cars,
// but cannot distinguish two charges of the same car with identical bounds.
type ownership struct {
	periods         []int
	possible, exact int
	concurrent      bool
}

func (m ChargingMeasurement) anchored(c Charge, vehicle, place string) bool {
	if m.ChosenVehicle != "" {
		return !m.ChosenStart.IsZero() && vehicle == m.ChosenVehicle && place == m.ChosenPlace && c.Start.After.Equal(m.ChosenStart) && c.End.Before.Equal(m.ChosenEnd)
	}
	return m.Method == "manual" && place == m.PlaceID && m.Start.Equal(c.Start.After) && m.End.Equal(c.End.Before)
}

// MatchMeasurements counts every possible owner before considering coverage.
// A second possible car, even off the requested page, rules out automatic attribution.
func MatchMeasurements(page []Charge, vehicle string, places []Place, observations []ChargingMeasurement, candidates iter.Seq2[string, Charge]) {
	counts := make([]ownership, len(observations))
	for i, m := range observations {
		counts[i].periods = make([]int, len(m.Periods))
	}
	for id, c := range candidates {
		p, _ := PlaceOf(c, places)
		for j, m := range observations {
			// Only another vehicle charging at this place establishes concurrency.
			// A submitted charger label alone cannot invalidate another writer's split.
			if m.Supply != nil && id != vehicle && p.ID != "" && m.PlaceID == p.ID && c.Start.Before.Before(c.End.After) && m.Start.Before(c.End.After) && c.Start.Before.Before(m.End) {
				counts[j].concurrent = true
			}
			if m.overlaps(c, id, p.ID) {
				counts[j].possible++
				for k, p := range m.Periods {
					if p.overlaps(c) {
						counts[j].periods[k]++
					}
				}
				if m.anchored(c, id, p.ID) {
					counts[j].exact++
				}
			}
		}
	}
	for i, c := range page {
		p, _ := PlaceOf(c, places)
		page[i].Measurement = selectMeasurement(c, vehicle, p.ID, observations, counts)
	}
}

func selectMeasurement(c Charge, vehicle, place string, observations []ChargingMeasurement, counts []ownership) MeasurementMatch {
	var match MeasurementMatch
	var chosen *ChargingMeasurement
	conflict, splitConflict := false, false
	windowsMatch := true
	for j := range observations {
		m := &observations[j]
		if !m.overlaps(c, vehicle, place) {
			continue
		}
		count := counts[j]
		manual := m.Method == "manual"
		anchored := m.anchored(c, vehicle, place) && count.exact == 1
		// Once assigned, keep the same session out of every other charge.
		if (manual || m.ChosenVehicle != "") && count.exact == 1 && !anchored {
			continue
		}
		usable := manual || m.covers(c)
		selectable := usable
		if len(m.Periods) > 0 {
			m, count.possible = m.deliveryFor(c, count.periods)
			if m == nil {
				// A correction may move every period outside the original
				// charge. Keep the pending link visible solely for undo.
				original := &observations[j]
				if original.ChosenVehicle == vehicle && vehicle != "" && !anchored {
					match.Options = append(match.Options, MeasurementOption{Reading: original, Chosen: true, Confirm: true})
					if match.Selected == nil {
						match.Reason = "confirmation"
					}
				}
				continue
			}
			usable = m.coversDelivery(c)
			// A saved choice binds the entire observation to one charge.
			selectable = usable && len(m.Periods) == len(observations[j].Periods)
		}
		o := MeasurementOption{Reading: m, Selectable: selectable}
		o.Confirm = (manual || m.ChosenVehicle != "") && !anchored
		// A pending choice can still be undone on its original vehicle.
		o.Chosen = m.ChosenVehicle != "" && m.ChosenVehicle == vehicle
		match.Options = append(match.Options, o)
		switch {
		case o.Confirm:
			if match.Selected == nil {
				match.Reason = "confirmation"
			}
			continue
		case !manual && !o.Chosen && count.possible != 1:
			if match.Selected == nil && match.Reason != "confirmation" {
				match.Reason = "ambiguous"
			}
			continue
		case !usable:
			if match.Reason == "" {
				match.Reason = "incomplete"
			}
			continue
		}
		if len(m.Periods) > 0 && !m.covers(c) {
			windowsMatch = false
		}
		switch {
		case o.Chosen:
			chosen = withOverlap(m, count.concurrent)
		case match.Selected == nil:
			match.Reason, match.Selected = "matched", withOverlap(m, count.concurrent)
		case !sameDeliveredEnergy(match.Selected, m):
			conflict = true
		case !sameSupply(match.Selected.Supply, m.Supply):
			splitConflict = true
		default:
			match.Reason = "duplicate"
		}
	}
	switch {
	case chosen != nil:
		match.Reason, match.Selected = "chosen", chosen
	case conflict:
		match.Reason, match.Selected = "conflict", nil
	case splitConflict:
		match.agreedWindowMatches = windowsMatch
		match.AgreedKWh = known(match.Selected.KWh)
		match.Reason, match.Selected = "conflict", nil
	}
	return match
}

func withOverlap(m *ChargingMeasurement, concurrent bool) *ChargingMeasurement {
	if !concurrent {
		return m
	}
	copy := *m
	copy.Overlap = true
	return &copy
}

// Period subsets are re-summed on read. Preserve exact comparison for
// legacy totals that did not pass through that arithmetic.
func sameDeliveredEnergy(a, b *ChargingMeasurement) bool {
	return a.KWh == b.KWh || (len(a.Periods) > 0 || len(b.Periods) > 0) && math.Abs(a.KWh-b.KWh) <= energyToleranceKWh
}
