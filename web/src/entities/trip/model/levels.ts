import type { Trip } from './Trip'

// TripLevels is a trip's state of charge and range at both ends, and the energy between
// them.
export interface TripLevels {
  start_soc_pct: number | null
  end_soc_pct: number | null
  start_range_km: number | null
  end_range_km: number | null
  energy_kwh: number | null
  // recorded: the levels come from the recording that completes the trip.
  recorded: boolean
}

// tripLevels is a trip's levels as the car measured them: those of the recording that
// completes it, when it has both (the API may have uploaded none around the drive), else
// the trip's own, which the statistics and the cost count either way.
export function tripLevels(trip: Trip): TripLevels {
  const c = trip.completion
  if (c && c.start_soc_pct !== null && c.end_soc_pct !== null)
    return {
      start_soc_pct: c.start_soc_pct,
      end_soc_pct: c.end_soc_pct,
      start_range_km: c.start_range_km,
      end_range_km: c.end_range_km,
      energy_kwh: c.energy_kwh,
      recorded: true,
    }
  return {
    start_soc_pct: trip.start_soc_pct,
    end_soc_pct: trip.end_soc_pct,
    start_range_km: trip.start_range_km,
    end_range_km: trip.end_range_km,
    energy_kwh: trip.energy_kwh,
    recorded: false,
  }
}
