import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  attachOrphanRefuelCost,
  deleteOrphanRefuelCost,
  deleteRefuelCost,
  fetchOrphanRefuelCosts,
  fetchRefuels,
  setRefuelCost,
} from '@/entities/refuel'
import cost from '@fixtures/refuel-cost.json'
import orphans from '@fixtures/refuel-orphans.json'
import refuels from '@fixtures/refuels.json'
import { json, stubFetch } from '@test/http'

afterEach(() => vi.unstubAllGlobals())

describe('refuelApi', () => {
  it("reads a vehicle's refuels of a period, a page at a time", async () => {
    const requests = stubFetch({ 'GET /vehicles/v1/refuels': () => json(refuels) })
    await expect(
      fetchRefuels('v1', { from: '2026-09-01T00:00:00Z', cursor: 'next' }),
    ).resolves.toEqual(refuels)
    const query = new URL(requests[0]?.url ?? '').searchParams
    expect(query.get('from')).toBe('2026-09-01T00:00:00Z')
    expect(query.get('cursor')).toBe('next')
  })

  it('enters and deletes a cost', async () => {
    const path = `/vehicles/v1/refuels/${encodeURIComponent(cost.id)}/cost`
    const requests = stubFetch({
      [`PUT ${path}`]: () => json(cost),
      [`DELETE ${path}`]: () => json(undefined, 204),
    })
    const body = { amount_minor: 100, litres: null, note: null }
    await expect(setRefuelCost('v1', cost.id, body)).resolves.toEqual(cost)
    await expect(requests[0]?.json()).resolves.toEqual(body)
    await deleteRefuelCost('v1', cost.id)
    expect(requests[1]?.method).toBe('DELETE')
  })

  it('lists, attaches and deletes the orphaned costs', async () => {
    const requests = stubFetch({
      'GET /refuel-costs/orphans': () => json(orphans),
      'PUT /refuel-costs/orphans/o1/refuel': () => json(cost),
      'DELETE /refuel-costs/orphans/o1': () => json(undefined, 204),
    })
    await expect(fetchOrphanRefuelCosts()).resolves.toEqual(orphans.items)
    await expect(attachOrphanRefuelCost('o1', 'v1', cost.id)).resolves.toEqual(cost)
    await expect(requests[1]?.json()).resolves.toEqual({ vehicle: 'v1', refuel: cost.id })
    await deleteOrphanRefuelCost('o1')
    expect(requests[2]?.method).toBe('DELETE')
  })
})
