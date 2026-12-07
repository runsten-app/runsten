import { describe, expect, it } from 'vitest'
import type { Trip } from '@/entities/trip'
import {
  canChain,
  chainCost,
  chainDistanceKm,
  chainDuration,
  chainTrips,
} from '@/widgets/trip-list/model/groupStops'
import costed from '@fixtures/trip-cost.json'
import page2 from '@fixtures/trips-page-2.json'

const base = page2.items[0] as Trip
const withCost = costed as Trip

function leg(
  id: string,
  startAfter: string,
  startBefore: string,
  endAfter: string,
  endBefore: string,
  over: Partial<Trip> = {},
): Trip {
  return {
    ...base,
    id,
    detected_at: startBefore,
    start: { after: startAfter, before: startBefore },
    end: { after: endAfter, before: endBefore },
    start_soc_pct: 50,
    end_soc_pct: 50,
    ...over,
  }
}

describe('canChain', () => {
  it('chains consecutive legs with a pause up to 15 minutes', () => {
    const a = leg(
      'a',
      '2026-09-28T06:50:00Z',
      '2026-09-28T06:51:00Z',
      '2026-09-28T07:00:00Z',
      '2026-09-28T07:00:30Z',
    )
    const b = leg(
      'b',
      '2026-09-28T07:08:00Z',
      '2026-09-28T07:08:30Z',
      '2026-09-28T07:20:00Z',
      '2026-09-28T07:21:00Z',
    )
    expect(canChain(a, b)).toBe(true)
  })

  it('does not chain when pause exceeds 15 minutes', () => {
    const a = leg(
      'a',
      '2026-09-28T06:50:00Z',
      '2026-09-28T06:51:00Z',
      '2026-09-28T07:00:00Z',
      '2026-09-28T07:00:30Z',
    )
    const b = leg(
      'b',
      '2026-09-28T07:15:00Z',
      '2026-09-28T07:15:01Z',
      '2026-09-28T07:25:00Z',
      '2026-09-28T07:26:00Z',
    )
    expect(canChain(a, b)).toBe(false)
  })

  it('does not chain across a charging stop (SoC rise >= 2%)', () => {
    const a = leg(
      'a',
      '2026-09-28T06:50:00Z',
      '2026-09-28T06:51:00Z',
      '2026-09-28T07:00:00Z',
      '2026-09-28T07:01:00Z',
      {
        end_soc_pct: 50,
      },
    )
    const b = leg(
      'b',
      '2026-09-28T07:10:00Z',
      '2026-09-28T07:11:00Z',
      '2026-09-28T07:25:00Z',
      '2026-09-28T07:26:00Z',
      {
        start_soc_pct: 55,
      },
    )
    expect(canChain(a, b)).toBe(false)
  })

  it('does not chain overlapping or duplicate timestamps', () => {
    expect(canChain(withCost, withCost)).toBe(false)
    const a = leg(
      'a',
      '2026-09-28T06:50:00Z',
      '2026-09-28T06:51:00Z',
      '2026-09-28T07:00:00Z',
      '2026-09-28T07:05:00Z',
    )
    const b = leg(
      'b',
      '2026-09-28T07:04:00Z',
      '2026-09-28T07:06:00Z',
      '2026-09-28T07:15:00Z',
      '2026-09-28T07:16:00Z',
    )
    expect(canChain(a, b)).toBe(false)
  })
})

describe('chainTrips', () => {
  it('groups two observed legs with an 8-minute pause chronologically', () => {
    const first = leg(
      'leg-1',
      '2026-09-28T06:50:00Z',
      '2026-09-28T06:51:00Z',
      '2026-09-28T07:00:00Z',
      '2026-09-28T07:01:00Z',
    )
    const second = leg(
      'leg-2',
      '2026-09-28T07:08:00Z',
      '2026-09-28T07:09:00Z',
      '2026-09-28T07:20:00Z',
      '2026-09-28T07:21:00Z',
    )
    expect(chainTrips([second, first])).toEqual([
      {
        id: 'leg-2',
        start: first.start,
        end: second.end,
        legs: [first, second],
      },
    ])
  })

  it('groups three consecutive legs with two short stops into one chain', () => {
    const first = leg(
      'leg-1',
      '2026-09-28T06:50:00Z',
      '2026-09-28T06:51:00Z',
      '2026-09-28T07:00:00Z',
      '2026-09-28T07:01:00Z',
    )
    const second = leg(
      'leg-2',
      '2026-09-28T07:05:00Z',
      '2026-09-28T07:06:00Z',
      '2026-09-28T07:12:00Z',
      '2026-09-28T07:13:00Z',
    )
    const third = leg(
      'leg-3',
      '2026-09-28T07:17:00Z',
      '2026-09-28T07:18:00Z',
      '2026-09-28T07:30:00Z',
      '2026-09-28T07:31:00Z',
    )
    const chains = chainTrips([third, second, first])
    expect(chains).toHaveLength(1)
    expect(chains[0]?.id).toBe('leg-3')
    expect(chains[0]?.legs.map((l) => l.id)).toEqual(['leg-1', 'leg-2', 'leg-3'])
    expect(chains[0]?.start).toEqual(first.start)
    expect(chains[0]?.end).toEqual(third.end)
  })

  it('groups an observed leg followed within 15 min by a reconstructed leg (real underground-garage commute)', () => {
    const shortExit = leg(
      'short',
      '2026-12-06T22:49:04Z',
      '2026-12-07T05:58:34Z',
      '2026-12-07T05:59:14Z',
      '2026-12-07T05:59:34Z',
      { distance_km: 0.498, start_soc_pct: 41, end_soc_pct: 41 },
    )
    const toWork = leg(
      'work',
      '2026-12-07T06:01:54Z',
      '2026-12-07T06:12:12Z',
      '2026-12-07T06:01:54Z',
      '2026-12-07T06:12:12Z',
      { reconstructed: true, distance_km: 2.439, start_soc_pct: 41, end_soc_pct: 39 },
    )
    const chains = chainTrips([toWork, shortExit])
    expect(chains).toHaveLength(1)
    expect(chains[0]?.legs.map((l) => l.id)).toEqual(['short', 'work'])
  })

  it('keeps trips separated by more than 15 minutes as separate chains', () => {
    const first = leg(
      'leg-1',
      '2026-09-28T06:50:00Z',
      '2026-09-28T06:51:00Z',
      '2026-09-28T07:00:00Z',
      '2026-09-28T07:01:00Z',
    )
    const second = leg(
      'leg-2',
      '2026-09-28T07:20:00Z',
      '2026-09-28T07:21:00Z',
      '2026-09-28T07:35:00Z',
      '2026-09-28T07:36:00Z',
    )
    const chains = chainTrips([second, first])
    expect(chains).toHaveLength(2)
    expect(chains.map((c) => c.id)).toEqual(['leg-2', 'leg-1'])
  })
})

describe('chain aggregations', () => {
  it('sums distances unless any leg has null distance', () => {
    const a = leg(
      'a',
      '2026-09-28T06:50:00Z',
      '2026-09-28T06:50:00Z',
      '2026-09-28T07:00:00Z',
      '2026-09-28T07:00:00Z',
      {
        distance_km: 0.498,
      },
    )
    const b = leg(
      'b',
      '2026-09-28T07:05:00Z',
      '2026-09-28T07:05:00Z',
      '2026-09-28T07:15:00Z',
      '2026-09-28T07:15:00Z',
      {
        distance_km: 2.439,
      },
    )
    expect(chainDistanceKm([a, b])).toBeCloseTo(2.937)
    expect(chainDistanceKm([a, { ...b, distance_km: null }])).toBeNull()
    expect(chainDistanceKm([])).toBeNull()
  })

  it('sums observed driving durations without pause time, and returns null if any leg is reconstructed', () => {
    const a = leg(
      'a',
      '2026-09-28T06:50:00Z',
      '2026-09-28T06:51:00Z',
      '2026-09-28T07:00:00Z',
      '2026-09-28T07:01:00Z',
    )
    const b = leg(
      'b',
      '2026-09-28T07:08:00Z',
      '2026-09-28T07:09:00Z',
      '2026-09-28T07:19:00Z',
      '2026-09-28T07:20:00Z',
    )
    expect(chainDuration([a, b])).toEqual({ min: 19 * 60_000, max: 23 * 60_000 })
    expect(chainDuration([a, { ...b, reconstructed: true }])).toBeNull()
    expect(chainDuration([])).toBeNull()
  })

  it('sums costs in the same currency and computes combined cost per 100 km', () => {
    const a: Trip = {
      ...withCost,
      id: 'a',
      distance_km: 10,
      cost: withCost.cost ? { ...withCost.cost, min_minor: 100, max_minor: 100 } : null,
    }
    const b: Trip = {
      ...withCost,
      id: 'b',
      distance_km: 30,
      cost: withCost.cost ? { ...withCost.cost, min_minor: 300, max_minor: 320 } : null,
    }
    expect(chainCost([a, b])).toEqual({
      currency: 'EUR',
      min_minor: 400,
      max_minor: 420,
      per_100km: { min_minor: 1000, max_minor: 1050 },
    })
    expect(chainCost([a, { ...b, cost: null }])).toBeNull()
    expect(
      chainCost([a, { ...b, cost: b.cost ? { ...b.cost, currency: 'CHF' } : null }]),
    ).toBeNull()
    expect(chainCost([a, { ...b, cost: b.cost ? { ...b.cost, per_100km: null } : null }])).toEqual({
      currency: 'EUR',
      min_minor: 400,
      max_minor: 420,
      per_100km: null,
    })
  })
})
