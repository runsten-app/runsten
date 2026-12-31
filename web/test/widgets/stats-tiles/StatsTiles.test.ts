import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Stats } from '@/entities/stats'
import { ApiError } from '@/shared/api'
import { StatsTiles } from '@/widgets/stats-tiles'
import stats from '@fixtures/stats.json'
import fuelled from '@fixtures/stats-fuel.json'
import hybrid from '@fixtures/stats-refuels.json'
import { heard, mountWith, seen, testRouter } from '@test/utils'

const { fetchStats } = vi.hoisted(() => ({ fetchStats: vi.fn() }))
vi.mock('@/entities/stats', async (original) => ({
  ...(await original<typeof import('@/entities/stats')>()),
  fetchStats,
}))

beforeEach(() => {
  fetchStats.mockReset()
})

const plain = (s = '') => s.replace(/\s+/g, ' ').trim()
const props = { vehicle: 'v1', from: 'a', to: 'b', bucket: 'day' }

async function tiles(p: Record<string, unknown> = {}) {
  const { wrapper } = mountWith(StatsTiles, { props: { ...props, ...p } })
  await flushPromises()
  return wrapper
}

// tile is the label, the value and the notes of a tile.
function tile(w: Awaited<ReturnType<typeof tiles>>, key: string) {
  const t = w.find(`.tile.${key}`)
  return {
    label: t.find('dt').text(),
    value: seen(t.find('.value').element),
    notes: t.findAll('.note').map((n) => plain(n.text())),
  }
}

describe('StatsTiles', () => {
  it('reads the period with its split, and tells each total with what it lacks', async () => {
    fetchStats.mockResolvedValue(stats)
    const w = await tiles()
    expect(fetchStats).toHaveBeenCalledWith('v1', { from: 'a', to: 'b', tz: 'UTC', bucket: 'day' })
    // A description list of div groups only.
    expect(w.findAll('dl > *').every((c) => c.element.tagName === 'DIV')).toBe(true)
    expect(tile(w, 'distance')).toEqual({ label: 'Distance', value: '73 km', notes: [] })
    expect(tile(w, 'mileage')).toEqual({
      label: 'Odometer',
      value: '12,473 km',
      notes: ['73 km over the period, by the odometer'],
    })
    expect(tile(w, 'trips')).toEqual({
      label: 'Trips',
      value: '3',
      notes: ['including 1 reconstructed'],
    })
    // A range is its two bounds, never a midpoint.
    expect(tile(w, 'driving-time').value).toMatch(
      /^At least 1 hr, 21 mins? At most 1 hr, 35 mins?$/,
    )
    expect(tile(w, 'driving-time').notes).toEqual(['1 reconstructed trip, without a duration'])
    expect(tile(w, 'consumption').value).toBe('18.8 kWh/100 km')
    expect(tile(w, 'energy')).toEqual({
      label: 'Energy at the charger',
      value: '50 kWh',
      notes: ['2 estimated'],
    })
    expect(tile(w, 'charges').notes).toEqual(['1 AC, 0 DC', '1 of unknown type'])
    expect(tile(w, 'parked').value).toBe('0% per day')
    expect(tile(w, 'parked').notes).toContain('unknown for 3 intervals')
  })

  it('tells the power lost while parked and the time asleep, where known', async () => {
    const s = structuredClone(stats) as Stats
    s.totals.parked = { ...s.totals.parked, power_w: 38.6, asleep_share: 0.912 }
    fetchStats.mockResolvedValue(s)
    const w = await tiles()
    expect(tile(w, 'parked').notes).toEqual(
      expect.arrayContaining(['39 W lost on average', 'asleep 91% of the time read']),
    )
    s.totals.parked = { ...s.totals.parked, power_w: null, asleep_share: null }
    fetchStats.mockResolvedValue(s)
    const none = await tiles({ vehicle: 'v2' })
    expect(tile(none, 'parked').notes.join(' ')).not.toMatch(/ W |asleep/)
  })

  it('leads from the loss while parked to each stop, over the same period', async () => {
    fetchStats.mockResolvedValue(stats)
    const router = testRouter()
    await router.push('/vehicles/v1/stats?from=2026-09-01&to=2026-09-30')
    const { wrapper } = mountWith(StatsTiles, { router, props })
    await flushPromises()
    const link = wrapper.find('.tile.parked a.more')
    expect(link.text()).toBe('See the detail, stop by stop')
    expect(link.attributes('href')).toBe('/vehicles/v1/stats/parked?from=2026-09-01&to=2026-09-30')
    // No stop, no link.
    const s = structuredClone(stats) as Stats
    s.totals.parked.intervals = 0
    fetchStats.mockResolvedValue(s)
    const none = await tiles({ vehicle: 'v2' })
    expect(none.find('.tile.parked a').exists()).toBe(false)
  })

  it('says unknown, never 0, for an average over nothing', async () => {
    const s = structuredClone(stats) as Stats
    s.totals.trips.consumption_kwh_per_100km = null
    s.totals.trips.distance_unknown = 2
    s.totals.parked.soc_loss_pct_per_day = null
    s.totals.charges.estimated = 1
    fetchStats.mockResolvedValue(s)
    const w = await tiles()
    expect(tile(w, 'consumption').value).toBe('Unknown')
    expect(tile(w, 'distance').notes).toEqual(['unknown for 2 trips'])
    s.totals.odometer = { start_km: null, end_km: null, distance_km: null }
    fetchStats.mockResolvedValue(s)
    const none = await tiles({ vehicle: 'v2' })
    expect(tile(none, 'mileage')).toEqual({ label: 'Odometer', value: 'Unknown', notes: [] })
    expect(tile(w, 'parked').value).toBe('Unknown')
    expect(tile(w, 'energy').notes).toContain('energy unknown for 1 charge')
  })

  it('tells the cost of the charges, a range read as words, with the entered and unknown', async () => {
    const s = structuredClone(stats) as Stats
    s.totals.charges.cost_unknown = 1
    fetchStats.mockResolvedValue(s)
    const w = await tiles()
    expect(tile(w, 'cost')).toEqual({
      label: 'Cost of charges',
      value: '€13.74 – €14.29',
      notes: [
        'Estimated from the tariffs, or entered; a range when the times of the charges are not known',
        'unknown for 1 charge',
        '1 cost entered',
      ],
    })
    expect(heard(w.find('.tile.cost .value').element)).toBe('from €13.74 to €14.29')
  })

  // An orphaned cost was entered for a charge detected again, which most often has its
  // tariff's cost: added to the total, it would count that charge twice.
  it('tells the costs without a charge apart, never in the total, with a way to them', async () => {
    fetchStats.mockResolvedValue(stats)
    const router = testRouter()
    const { wrapper } = mountWith(StatsTiles, { router, props })
    await flushPromises()
    expect(plain(wrapper.find('.orphans').text())).toBe(
      '1 cost without a charge: €12.40, not in the total. See the settings',
    )
    expect(wrapper.find('dl .orphans').exists()).toBe(false)
    expect(wrapper.find('.orphans a').attributes('href')).toBe('/settings')
    expect(wrapper.find('.orphans a').classes()).toContain('text-primary')
  })

  it('distinguishes no charges from charges without energy', async () => {
    const s = structuredClone(stats) as Stats
    Object.assign(s.totals.charges, { estimated: 0, measured: 0, charger_kwh: 0 })
    fetchStats.mockResolvedValue(s)
    expect(tile(await tiles(), 'energy').value).toBe('Unknown')
    s.totals.charges.count = 0
    expect(tile(await tiles(), 'energy').value).toBe('0 kWh')
  })

  it('says unknown when every cost is, and zero over no charge', async () => {
    const s = structuredClone(stats) as Stats
    s.totals.charges.cost_unknown = s.totals.charges.count
    s.totals.charges.cost_entered = 0
    fetchStats.mockResolvedValue(s)
    expect(tile(await tiles(), 'cost').value).toBe('Unknown')
    s.totals.charges = { ...s.totals.charges, count: 0, cost_unknown: 0 }
    s.totals.charges.cost = { min_minor: 0, max_minor: 0 }
    expect(tile(await tiles(), 'cost').value).toBe('€0.00')
  })

  // What driving cost differs from what charging cost: the trips' energy at the price
  // of the kWh of the 30 days before each.
  it('tells the driving cost, as bounds, and the cost per 100 km, one amount when close', async () => {
    const s = structuredClone(stats) as Stats
    s.totals.trips = {
      ...s.totals.trips,
      count: 4,
      cost: { min_minor: 3690, max_minor: 3820 },
      cost_unknown: 1,
      cost_per_100km: { min_minor: 255, max_minor: 265 },
    }
    fetchStats.mockResolvedValue(s)
    const w = await tiles()
    expect(tile(w, 'cost-per-100km')).toEqual({
      label: 'Cost per 100 km',
      value: '€2.60',
      notes: ['Over the trips with a known cost and distance', 'unknown for 1 trip'],
    })
    const driving = w.find('.tile.driving-cost')
    expect(driving.find('dt').text()).toBe('Driving cost')
    expect(driving.findAll('.bound').map((b) => plain(b.text()))).toEqual([
      'At least €36.90',
      'At most €38.20',
    ])
    s.totals.trips.cost = { min_minor: 3690, max_minor: 3690 }
    s.totals.trips.cost_per_100km = { min_minor: 200, max_minor: 300 }
    const exact = await tiles({ vehicle: 'v2' })
    expect(tile(exact, 'driving-cost').value).toBe('€36.90')
    expect(tile(exact, 'cost-per-100km').value).toBe('€2.00 – €3.00')
  })

  it('says unknown when no trip has a cost, or none has a distance', async () => {
    const s = structuredClone(stats) as Stats
    s.totals.trips = { ...s.totals.trips, cost_unknown: s.totals.trips.count, cost_per_100km: null }
    fetchStats.mockResolvedValue(s)
    const w = await tiles()
    expect(tile(w, 'driving-cost').value).toBe('Unknown')
    expect(tile(w, 'cost-per-100km').value).toBe('Unknown')
  })

  it('shows no cost without a currency, nor the costs without a charge', async () => {
    fetchStats.mockResolvedValue({ ...stats, currency: null })
    const w = await tiles()
    expect(w.find('.tile.driving-cost').exists()).toBe(false)
    expect(w.find('.tile.cost-per-100km').exists()).toBe(false)
    expect(w.find('.tile.cost').exists()).toBe(false)
    expect(w.find('.orphans').exists()).toBe(false)
  })

  it.each([
    [new ApiError(400, 'invalid_parameter', ''), 'too many intervals'],
    [new ApiError(404, 'not_found', ''), 'vehicle'],
    [new ApiError(500, 'internal', ''), 'could not be loaded'],
  ])('tells a failure: %s', async (err, text) => {
    fetchStats.mockRejectedValue(err)
    const w = await tiles()
    expect(w.find('.v-alert').text()).toContain(text)
    expect(w.find('dl').exists()).toBe(false)
  })

  it("tells a plug-in hybrid's refuels: what was paid, how much, and what lacks", async () => {
    fetchStats.mockResolvedValue(hybrid)
    const w = await tiles()
    expect(tile(w, 'refuels')).toEqual({
      label: 'Refuels',
      value: '€987.50',
      notes: [
        '2 refuels · 68.6 l',
        '1 refuel without a price, not in the total',
        '1 cost without a refuel: €0.77, not in the total.',
      ],
    })
    expect(w.find('.tile.refuels a').attributes('href')).toBe('/settings')
  })

  it('marks a total with an estimate in it, says how much, and credits the prices', async () => {
    const s = structuredClone(hybrid) as Stats
    s.totals.refuels = {
      ...s.totals.refuels,
      cost: { min_minor: 14800, max_minor: 14800 },
      cost_estimated: { count: 1, amount_minor: 6800 },
      cost_unknown: 0,
      orphaned_costs: { count: 0, amount_minor: 0 },
    }
    fetchStats.mockResolvedValue(s)
    const w = await tiles()
    expect(tile(w, 'refuels')).toMatchObject({
      value: '≈ €148.00',
      notes: ['2 refuels · 68.6 l', 'including €68.00 estimated'],
    })
    expect(heard(w.find('.tile.refuels .value').element)).toContain('about €148.00')
    expect(w.find('.fuel-price-credits').text()).toContain('European Commission')
  })

  it('credits no prices without an estimate in the total', async () => {
    fetchStats.mockResolvedValue(hybrid)
    const w = await tiles()
    expect(tile(w, 'refuels').value).toBe('€987.50')
    expect(w.find('.fuel-price-credits').exists()).toBe(false)
  })

  it('says no cost lacks when none is told, for want of a currency', async () => {
    fetchStats.mockResolvedValue({ ...hybrid, currency: null } as Stats)
    expect(tile(await tiles(), 'refuels')).toMatchObject({ value: '68.6 l', notes: ['2 refuels'] })
  })

  it('tells the litres where no cost is known', async () => {
    const s = structuredClone(hybrid) as Stats
    s.totals.refuels = {
      ...s.totals.refuels,
      cost: { min_minor: 0, max_minor: 0 },
      cost_unknown: 2,
      orphaned_costs: { count: 0, amount_minor: 0 },
    }
    fetchStats.mockResolvedValue(s)
    const w = await tiles()
    expect(tile(w, 'refuels')).toMatchObject({
      value: '68.6 l',
      notes: ['2 refuels', '2 refuels without a price'],
    })
    expect(w.find('.tile.refuels a').exists()).toBe(false)
  })

  it("tells what a plug-in hybrid's trips burned, and those on the battery alone", async () => {
    fetchStats.mockResolvedValue(fuelled)
    const w = await tiles()
    expect(tile(w, 'fuel')).toEqual({
      label: 'Fuel burned',
      value: '0.04 l',
      notes: ['0.1 l/100 km on average', 'unknown for 2 trips'],
    })
    expect(tile(w, 'battery-alone')).toEqual({
      label: 'On the battery alone',
      value: '1 trip',
      notes: ['32 km', '18.8 kWh/100 km (estimated)'],
    })
    // Neither of the two an electric car has, which could only be unknown here.
    expect(w.find('.tile.consumption').exists()).toBe(false)
    expect(w.find('.tile.cost-per-100km').exists()).toBe(false)
    expect(tile(w, 'driving-cost').notes[0]).toBe(
      "The electricity only of the period's trips, at the price of the kWh of the 30 days before each",
    )
  })

  it('says unknown, never 0, when no trip tells its fuel', async () => {
    const s = structuredClone(fuelled) as Stats
    s.totals.trips.fuel = {
      litres: 0,
      unknown: 3,
      l_per_100km: null,
      electric: { count: 0, distance_km: 0, consumption_kwh_per_100km: null },
    }
    fetchStats.mockResolvedValue(s)
    const w = await tiles()
    expect(tile(w, 'fuel')).toMatchObject({ value: 'Unknown', notes: ['unknown for 3 trips'] })
    expect(w.find('.tile.battery-alone').exists()).toBe(false)
  })

  it('has no fuel tiles for an electric car', async () => {
    fetchStats.mockResolvedValue(stats)
    const w = await tiles()
    expect(w.find('.tile.fuel').exists()).toBe(false)
    expect(w.find('.tile.battery-alone').exists()).toBe(false)
  })

  it('has no refuels tile for an electric car', async () => {
    fetchStats.mockResolvedValue(stats)
    const w = await tiles()
    expect(w.find('.tile.refuels').exists()).toBe(false)
  })
})
