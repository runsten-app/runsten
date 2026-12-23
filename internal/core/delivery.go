package core

import (
	"math"
	"time"
)

const energyToleranceKWh = 1e-8

// DeliveryPeriod records a meter delta between two observations of the charger.
type DeliveryPeriod struct {
	Start time.Time `json:"started_at"`
	End   time.Time `json:"ended_at"`
	KWh   float64   `json:"kwh" exclusiveMinimum:"0"`
}

// ValidPeriods requires the complete breakdown in one replacement so a retry
// or a missing request can never turn a subset into a complete charge.
func (m ChargingMeasurement) ValidPeriods() bool {
	prev := m.Start
	var total float64
	for _, p := range m.Periods {
		if p.Start.Before(prev) || !p.Start.Before(p.End) || p.End.After(m.End) || p.KWh <= 0 {
			return false
		}
		prev = p.End
		total += p.KWh
	}
	return math.Abs(total-m.KWh) <= energyToleranceKWh
}

func (p DeliveryPeriod) overlaps(c Charge) bool {
	return p.Start.Before(c.End.Before) && c.Start.After.Before(p.End)
}

// A polling offset may explain a late boundary, never a lack of overlap.
// Keep sustained consumption after the car stops out of automatic totals.
func (m ChargingMeasurement) coversDelivery(c Charge) bool {
	const lag = 3 * time.Minute
	return m.Coverage == "complete" && !m.Start.Before(c.Start.After.Add(-lag)) && !m.Start.After(c.Start.Before.Add(lag)) &&
		!m.End.Before(c.End.After.Add(-lag)) && !m.End.After(c.End.Before.Add(lag))
}

// subset retains the original timestamps. A whole-session supply estimate
// cannot be divided safely across charges.
func (m ChargingMeasurement) subset(periods []DeliveryPeriod) *ChargingMeasurement {
	if len(periods) == 0 {
		return nil
	}
	split := len(periods) != len(m.Periods)
	if split {
		m.KWh = 0
		for _, p := range periods {
			m.KWh += p.KWh
		}
	}
	m.Periods = periods
	m.Start, m.End = periods[0].Start, periods[len(periods)-1].End
	if m.Supply != nil && (split || !m.Supply.ValidFor(m)) {
		// Retain only intervals wholly attributable to a selected period.
		// Unknown supply must not be billed as grid energy.
		supply := &Supply{Method: m.Supply.Method, StorageOrOtherGeneration: m.Supply.StorageOrOtherGeneration}
		for _, interval := range m.Supply.Intervals {
			for _, p := range periods {
				if !interval.Start.Before(p.Start) && !interval.End.After(p.End) {
					supply.Intervals = append(supply.Intervals, interval)
					break
				}
			}
		}
		if !supply.ValidFor(m) {
			supply.Intervals = nil
		}
		m.Supply = supply
	}
	return &m
}

// Unassigned returns only the energy still awaiting a matching charge.
func (m ChargingMeasurement) Unassigned(used map[time.Time]bool) *ChargingMeasurement {
	if len(used) == 0 {
		return &m
	}
	var rest []DeliveryPeriod
	for _, p := range m.Periods {
		if !used[p.Start] {
			rest = append(rest, p)
		}
	}
	return m.subset(rest)
}

func (m ChargingMeasurement) deliveryFor(c Charge, owners []int) (*ChargingMeasurement, int) {
	var periods []DeliveryPeriod
	possible := 1
	for i, p := range m.Periods {
		if p.overlaps(c) {
			periods = append(periods, p)
			if owners[i] != 1 {
				possible = owners[i]
			}
		}
	}
	return m.subset(periods), possible
}
