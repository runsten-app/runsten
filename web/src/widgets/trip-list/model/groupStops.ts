import type { Trip } from '@/entities/trip'
import { honestDuration, type Duration } from '@/shared/lib'

// maxStopPauseMs is the longest pause between two consecutive trips to fold them together
// visually as one journey with stops (15 minutes).
export const maxStopPauseMs = 15 * 60_000

// minChargeSoC is the SoC rise between two legs that reveals a charging stop: trips across
// a charge stay separate even when short.
export const minChargeSoC = 2

export type TripChain = {
  id: string
  start: Trip['start']
  end: Trip['end']
  legs: Trip[]
}

export type ChainCost = {
  currency: string
  min_minor: number
  max_minor: number
  per_100km: { min_minor: number; max_minor: number } | null
}

// canChain reports whether older directly preceded newer with a short stop between them
// (at most 15 minutes) and no charging stop in between.
export function canChain(older: Trip, newer: Trip): boolean {
  const prevEndAfter = Date.parse(older.end.after)
  const prevEndBefore = Date.parse(older.end.before)
  const nextStartAfter = Date.parse(newer.start.after)
  const nextStartBefore = Date.parse(newer.start.before)
  if (
    Number.isNaN(prevEndAfter) ||
    Number.isNaN(prevEndBefore) ||
    Number.isNaN(nextStartAfter) ||
    Number.isNaN(nextStartBefore)
  ) {
    return false
  }
  if (nextStartAfter < prevEndBefore || nextStartBefore < prevEndAfter) return false
  if (nextStartBefore - prevEndAfter > maxStopPauseMs) return false
  if (
    older.end_soc_pct !== null &&
    newer.start_soc_pct !== null &&
    newer.start_soc_pct - older.end_soc_pct >= minChargeSoC
  ) {
    return false
  }
  return true
}

// chainTrips groups consecutive newest-first trips separated by short stops into chains
// whose legs are ordered chronologically (oldest first), while chains stay newest first.
export function chainTrips(trips: readonly Trip[]): TripChain[] {
  const chains: TripChain[] = []
  let i = 0
  while (i < trips.length) {
    const newest = trips[i]
    if (!newest) break
    const group: Trip[] = [newest]
    while (i + 1 < trips.length) {
      const older = trips[i + 1]
      const currentOldest = group.at(-1)
      if (!older || !currentOldest || !canChain(older, currentOldest)) break
      group.push(older)
      i++
    }
    const legs = group.reverse()
    const first = legs[0] ?? newest
    const last = legs.at(-1) ?? newest
    chains.push({
      id: newest.id,
      start: first.start,
      end: last.end,
      legs,
    })
    i++
  }
  return chains
}

// chainDistanceKm sums the distances of legs, or null when any leg lacks one.
export function chainDistanceKm(legs: readonly Trip[]): number | null {
  if (!legs.length) return null
  let sum = 0
  for (const leg of legs) {
    if (leg.distance_km === null) return null
    sum += leg.distance_km
  }
  return sum
}

// chainDuration sums the honest driving durations of observed legs (excluding pauses
// between stops), or null if any leg is reconstructed.
export function chainDuration(legs: readonly Trip[]): Duration | null {
  if (!legs.length) return null
  let min = 0
  let max = 0
  for (const leg of legs) {
    if (leg.reconstructed) return null
    const d = honestDuration(leg.start, leg.end)
    min += d.min
    max += d.max
  }
  return { min, max }
}

// chainCost sums leg costs when every leg has one in the same currency, deriving combined
// cost per 100 km when distance is positive and no positive-distance leg withholds it.
export function chainCost(legs: readonly Trip[]): ChainCost | null {
  if (!legs.length) return null
  let currency: string | null = null
  let min = 0
  let max = 0
  for (const leg of legs) {
    if (!leg.cost) return null
    if (currency === null) currency = leg.cost.currency
    else if (leg.cost.currency !== currency) return null
    min += leg.cost.min_minor
    max += leg.cost.max_minor
  }
  if (currency === null) return null
  const dist = chainDistanceKm(legs)
  const per100 =
    dist !== null &&
    dist > 0 &&
    !legs.some((l) => l.distance_km !== null && l.distance_km > 0 && l.cost?.per_100km === null)
      ? {
          min_minor: Math.floor((min * 100) / dist),
          max_minor: Math.ceil((max * 100) / dist),
        }
      : null
  return { currency, min_minor: min, max_minor: max, per_100km: per100 }
}
