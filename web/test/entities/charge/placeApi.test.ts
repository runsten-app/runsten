import { afterEach, describe, expect, it, vi } from 'vitest'
import { deleteChargePlace, setChargePlace } from '@/entities/charge'
import charge from '@fixtures/charge.json'
import { json, stubFetch } from '@test/http'

afterEach(() => vi.unstubAllGlobals())

const vehicle = 'v1'
const path = `/vehicles/${vehicle}/charges/${encodeURIComponent(charge.id)}/place`

describe('charge place API', () => {
  it('sets the place of a charge, or outside every place, and gets the charge back', async () => {
    const requests = stubFetch({ [`PUT ${path}`]: () => json(charge) })
    expect(await setChargePlace(vehicle, charge.id, 'p1')).toEqual(charge)
    expect(requests[0]?.headers.get('Content-Type')).toBe('application/json')
    expect(await requests[0]?.json()).toEqual({ place: 'p1' })
    await setChargePlace(vehicle, charge.id, null)
    expect(await requests[1]?.json()).toEqual({ place: null })
  })

  it('removes the place set by hand', async () => {
    const requests = stubFetch({ [`DELETE ${path}`]: () => new Response(null, { status: 204 }) })
    await deleteChargePlace(vehicle, charge.id)
    expect(requests).toHaveLength(1)
  })
})
