package core

import (
	"iter"
	"time"
)

// MeasurementKey is stable across corrections, token rotations and rebuilds.
type MeasurementKey struct {
	Source, Instance, ExternalKey string
}

// ChargingMeasurement describes delivered energy, never a period meter index.
type ChargingMeasurement struct {
	MeasurementKey
	Charger, PlaceID, VehicleID string
	Start, End                  time.Time
	KWh, ResolutionKWh          float64
	Coverage, Method            string
}

// MeasurementMatch is computed on read. Only a selected observation can change
// the displayed energy balance. Prices still use the original charge.
type MeasurementMatch struct {
	Reason   string
	Selected *ChargingMeasurement
}

func (m ChargingMeasurement) overlaps(c Charge, vehicle, place string) bool {
	return m.PlaceID == place && (m.VehicleID == "" || m.VehicleID == vehicle) &&
		m.Start.Before(c.End.Before) && c.Start.After.Before(m.End)
}

func (m ChargingMeasurement) covers(c Charge) bool {
	return m.Coverage == "complete" && !m.Start.Before(c.Start.After) && !m.Start.After(c.Start.Before) &&
		!m.End.Before(c.End.After) && !m.End.After(c.End.Before)
}

// MatchMeasurements counts every possible owner before considering coverage.
// A second possible car, even off the requested page, rules out attribution.
// Each input measurement must occur once, in stable source order.
func MatchMeasurements(page []Charge, vehicle string, places []Place, observations []ChargingMeasurement, candidates iter.Seq2[string, Charge]) {
	owners := make([]int, len(observations))
	for id, c := range candidates {
		p, ok := PlaceOf(c, places)
		if !ok {
			continue
		}
		for j, m := range observations {
			if m.overlaps(c, id, p.ID) {
				owners[j]++
			}
		}
	}
	for i := range page {
		c := &page[i]
		c.Measurement = MeasurementMatch{}
		if p, ok := PlaceOf(*c, places); ok {
			c.Measurement = selectMeasurement(*c, vehicle, p.ID, observations, owners)
		}
	}
}

// Only unique, complete observations compete. Any disagreement between them
// keeps the manufacturer's value, regardless of the order of the sources.
func selectMeasurement(c Charge, vehicle, place string, observations []ChargingMeasurement, owners []int) MeasurementMatch {
	var match MeasurementMatch
	for j := range observations {
		m := &observations[j]
		if !m.overlaps(c, vehicle, place) {
			continue
		}
		switch {
		case owners[j] != 1:
			if match.Selected == nil {
				match.Reason = "ambiguous"
			}
		case !m.covers(c):
			if match.Reason == "" {
				match.Reason = "incomplete"
			}
		case match.Selected == nil:
			match = MeasurementMatch{Reason: "matched", Selected: m}
		case match.Selected.KWh != m.KWh:
			return MeasurementMatch{Reason: "conflict"}
		default:
			// Equal totals from two paths are one reading, never two contributions.
			match.Reason = "duplicate"
		}
	}
	return match
}
