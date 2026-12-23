import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Trip } from '@/entities/trip'
import { sessionKeys } from '@/entities/session'
import { i18n } from '@/shared/i18n'
import { TripDetails } from '@/widgets/trip-details'
import session from '@fixtures/session.json'
import settings from '@fixtures/settings.json'
import unset from '@fixtures/settings-unset.json'
import stats from '@fixtures/stats.json'
import costed from '@fixtures/trip-cost.json'
import vehicle from '@fixtures/vehicle-model.json'
import { heard, mountWith, seen, testQueryClient } from '@test/utils'

// The public build's: no page lifts the limits.
vi.mock('@/entities/session/extensions', () => ({ limitsPage: null }))

const { fetchTrip, fetchStats, fetchVehicle, fetchSettings } = vi.hoisted(() => ({
  fetchTrip: vi.fn(),
  fetchStats: vi.fn(),
  fetchVehicle: vi.fn(),
  fetchSettings: vi.fn(),
}))
vi.mock('@/entities/trip', async (original) => ({
  ...(await original<typeof import('@/entities/trip')>()),
  fetchTrip,
}))
vi.mock('@/entities/stats', async (original) => ({
  ...(await original<typeof import('@/entities/stats')>()),
  fetchStats,
}))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  fetchVehicle,
}))
vi.mock('@/entities/settings', async (original) => ({
  ...(await original<typeof import('@/entities/settings')>()),
  fetchSettings,
}))

beforeEach(() => {
  fetchTrip.mockReset()
  fetchStats.mockReset()
  fetchStats.mockResolvedValue(stats)
  fetchVehicle.mockReset()
  fetchVehicle.mockResolvedValue(vehicle)
  fetchSettings.mockReset()
  fetchSettings.mockResolvedValue(settings)
})

async function mounted(trip: Trip, unavailable: string[] = []) {
  fetchTrip.mockResolvedValue(trip)
  const queryClient = testQueryClient()
  queryClient.setQueryData(sessionKeys.current(), {
    ...session,
    limits: unavailable.length ? { history_from: null, unavailable, unread_vehicles: [] } : null,
  })
  const { wrapper } = mountWith(TripDetails, { queryClient, props: { vehicle: 'v1', id: 'x' } })
  await flushPromises()
  return wrapper.find('.trip-cost')
}

type Card = Awaited<ReturnType<typeof mounted>>

// TripConsumption also requests the calendar month. Only the cost card reads these days.
const chargeDays = expect.objectContaining({
  from: '2026-08-29T00:00:00.000Z',
  to: '2026-09-29T00:00:00.000Z',
})

const notes = (c: Card) => c.findAll('.note').map((n) => seen(n.element))

describe('TripCost', () => {
  it('shows the amount, its price per kWh, the charges it rests on and where they charged', async () => {
    const c = await mounted(costed as Trip)
    expect(seen(c.find('h2').element)).toBe('Estimated trip cost 32 km')
    expect(seen(c.find('.amount').element)).toBe('€2.90 €9.06/100 km')
    expect(heard(c.find('.per-100km').element)).toBe('€9.06 per 100 km')
    expect(seen(c.find('.price .value').element)).toBe('€0.483/kWh')
    expect(seen(c.find('.basis .value').element)).toBe('Charges used · 1 of 1')
    expect(c.find('.bar').exists()).toBe(false)
    expect(c.findAll('.coverage i')).toHaveLength(1)
    expect(seen(c.find('.formula strong').element)).toBe('6 kWh')
    expect(seen(c.find('.calculation').element)).toBe('€8.50 ÷ 17.6 kWh ≈ €0.483/kWh')
    expect(c.find('.legend').attributes('aria-label')).toBe('Where that energy was charged')
    expect(c.get('.location strong').text()).toBe('AC elsewhere')
    expect(c.get('.link').text()).toBe('View charges')
    expect(fetchStats).not.toHaveBeenCalledWith('v1', chargeDays)
    expect(c.findAll('.legend a').map((a) => a.attributes('href'))).toEqual([
      '/vehicles/v1/charges?from=2026-08-29&to=2026-09-28&place=elsewhere&type=AC',
    ])
    expect(c.get('details').text()).toContain(i18n.global.t('trip.cost.note'))
  })

  it('splits the energy by place, then on DC elsewhere, and counts the charges left out', async () => {
    const trip = structuredClone(costed) as Trip
    if (!trip.cost) throw new Error('fixture without a cost')
    trip.cost = {
      ...trip.cost,
      min_minor: 300,
      max_minor: 350,
      price: {
        ...trip.cost.price,
        price_per_kwh: { min: 0.14412, max: 0.16 },
        energy_kwh: 50,
        charges: 6,
        left_out: 1,
        shares: [
          {
            place: { id: 'p1', name: 'Home' },
            type: null,
            energy_kwh: 39,
            price_per_kwh: { min: 0.12996, max: 0.12996 },
          },
          { place: null, type: 'DC', energy_kwh: 11, price_per_kwh: { min: 0.49, max: 0.49 } },
        ],
      },
    }
    const c = await mounted(trip)
    expect(seen(c.find('.amount .figure').element)).toBe('€3.00 – €3.50')
    expect(seen(c.find('.price .value').element)).toBe('€0.144/kWh – €0.16/kWh')
    expect(heard(c.find('.price .value').element)).toBe('from €0.144/kWh to €0.16/kWh')
    expect(seen(c.find('.basis .value').element)).toBe('Charges used · 6 of 7')
    expect(c.findAll('.bar span')).toHaveLength(2)
    expect(c.findAll('.coverage .omitted')).toHaveLength(1)
    expect(c.find('.calculation').exists()).toBe(false)
    expect(c.findAll('.legend .location').map((l) => seen(l.element))).toEqual([
      'Home 78% · €0.13/kWh',
      'DC elsewhere 22% · €0.49/kWh',
    ])
    expect(c.findAll('.legend a').map((a) => a.attributes('href'))).toEqual([
      '/vehicles/v1/charges?from=2026-08-29&to=2026-09-28&place=p1',
      '/vehicles/v1/charges?from=2026-08-29&to=2026-09-28&place=elsewhere&type=DC',
    ])
    expect(notes(c)).toEqual([
      '1 charge without a cost or an energy is not counted.',
      i18n.global.t('trip.cost.rangeNote'),
    ])
  })

  it('uses the place list count separately from the price window and handles long histories', async () => {
    const trip = structuredClone(costed) as Trip
    const data = structuredClone(stats)
    const group = data.charges_by_place.places[0]
    const price = trip.cost?.price
    const share = price?.shares[0]
    if (!group || !price || !share) throw new Error('incomplete trip or place fixture')
    price.charges = 80
    price.left_out = 5
    price.price_per_kwh = { min: 0.25006, max: 0.25006 }
    price.energy_kwh = 2000
    price.shares = [
      {
        ...share,
        place: group.place,
        type: null,
        energy_kwh: 2000,
      },
    ]
    group.count = 83
    fetchStats.mockResolvedValue(data)
    const c = await mounted(trip)
    expect(c.get('.link').text()).toBe('View all 83 charges here')
    expect(c.get('.basis .value').text()).toBe('Charges used · 80 of 85')
    expect(c.findAll('.coverage i')).toHaveLength(2)
    expect(c.find('.calculation').exists()).toBe(false)
  })

  it('keeps the filtered link and the price when the place count is unavailable', async () => {
    const trip = structuredClone(costed) as Trip
    const share = trip.cost?.price.shares[0]
    if (!share) throw new Error('fixture without a share')
    share.place = { id: 'p1', name: 'Home' }
    share.type = null
    fetchStats.mockRejectedValue(new Error('Statistics unavailable'))
    const c = await mounted(trip)
    expect(fetchStats).toHaveBeenCalledWith('v1', chargeDays)
    expect(c.get('.link').text()).toBe('View charges')
    expect(c.get('.share').attributes('href')).toContain('place=p1')
    expect(seen(c.get('.amount .figure').element)).toBe('€2.90')
  })

  it('does not imply a negative cost when the battery gained energy', async () => {
    const trip = structuredClone(costed) as Trip
    if (!trip.cost) throw new Error('fixture without a cost')
    trip.energy_kwh = -1
    trip.cost.min_minor = trip.cost.max_minor = 0
    trip.cost.per_100km = null
    const c = await mounted(trip)
    expect(seen(c.get('.amount .figure').element)).toBe('€0.00')
    expect(c.find('.formula').exists()).toBe(false)
  })

  it('says why a cost is unknown', async () => {
    let c = await mounted({ ...(costed as Trip), cost: null })
    expect(seen(c.find('.amount').element)).toBe('Unknown')
    expect(notes(c)).toEqual([i18n.global.t('trip.cost.noPrice')])
    c = await mounted({ ...(costed as Trip), cost: null, energy_kwh: null })
    expect(notes(c)).toEqual([i18n.global.t('trip.cost.noEnergy')])
  })

  it("tells a plug-in hybrid's cost is its electricity's", async () => {
    fetchVehicle.mockResolvedValue({
      ...vehicle,
      model: { ...vehicle.model, powertrain: 'plugin_hybrid' },
    })
    const c = await mounted({
      ...(costed as Trip),
      cost: { ...costed.cost, per_100km: null },
    } as Trip)
    expect(c.find('.per-100km').exists()).toBe(false)
    expect(notes(c)).toContain(i18n.global.t('trip.cost.hybrid'))
  })

  it('leads to the settings without a currency', async () => {
    fetchSettings.mockResolvedValue(unset)
    const c = await mounted({ ...(costed as Trip), cost: null })
    expect(c.find('.amount').exists()).toBe(false)
    expect(c.find('.choose-currency').attributes('href')).toBe('/settings')
  })

  it("says the costs are part of another offer, where the account's leaves them out", async () => {
    const c = await mounted({ ...(costed as Trip), cost: null }, ['costs'])
    expect(c.find('.feature-unavailable').text()).toContain(i18n.global.t('limits.tripCosts'))
    expect(c.find('.amount').exists()).toBe(false)
  })
})
