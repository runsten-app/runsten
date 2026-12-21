import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Stats } from '@/entities/stats'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import { PeriodTotals } from '@/widgets/period-totals'
import empty from '@fixtures/stats-empty.json'
import totals from '@fixtures/stats-totals.json'
import { heard, mountWith, seen } from '@test/utils'

const { fetchStats } = vi.hoisted(() => ({ fetchStats: vi.fn() }))
vi.mock('@/entities/stats', async (original) => ({
  ...(await original<typeof import('@/entities/stats')>()),
  fetchStats,
}))

beforeEach(() => {
  fetchStats.mockReset()
  i18n.global.locale.value = 'en'
})

const vehicle = 'v1'
const plain = (s = '') => s.replace(/\s+/g, ' ').trim()

async function line(props: Record<string, unknown>) {
  const { wrapper } = mountWith(PeriodTotals, { props: { vehicle, ...props } })
  await flushPromises()
  return wrapper.find('.period-totals')
}

// A copy of the totals with some changes.
function withTotals(change: (t: Stats['totals']) => void) {
  const s = structuredClone(totals) as Stats
  change(s.totals)
  return s
}

describe('PeriodTotals', () => {
  it('sums the trips: count, reconstructed, distance, estimated consumption', async () => {
    fetchStats.mockResolvedValue(totals)
    const p = await line({ kind: 'trips' })
    expect(plain(p.text())).toBe(
      '3 trips in all · including 1 reconstructed · 73 km · 18.8 kWh/100 km (estimated)',
    )
    expect(fetchStats).toHaveBeenCalledWith(vehicle, {
      from: undefined,
      to: undefined,
      tz: 'UTC',
      bucket: undefined,
    })
  })

  it('sums the charges: charger energy and coverage', async () => {
    fetchStats.mockResolvedValue(totals)
    const p = await line({ kind: 'charges' })
    expect(seen(p.element)).toBe(
      '2 charges in all · 50 kWh at the charger · €5.24 – €5.79 2 estimated · cost unknown for 1 charge · including 1 reconstructed · 1 of unknown type',
    )
  })

  it('distinguishes measured and estimated charges and retains hundredths', async () => {
    fetchStats.mockResolvedValue(
      withTotals((t) => {
        t.charges = { ...t.charges, measured: 1, estimated: 1, charger_kwh: 44.57 }
      }),
    )
    const p = await line({ kind: 'charges' })
    expect(seen(p.element)).toContain('44.57 kWh at the charger')
    expect(seen(p.element)).toContain('1 measured · 1 estimated')
  })

  // A range is read as words, not "5.24 dash 5.79".
  it('sums the known costs, read as a range by a screen reader', async () => {
    fetchStats.mockResolvedValue(totals)
    const p = await line({ kind: 'charges' })
    expect(heard(p.element)).toMatch(
      / · from €5\.24 to €5\.79 2 estimated · cost unknown for 1 charge/,
    )
  })

  it('tells the entered costs, and a single amount as it is', async () => {
    fetchStats.mockResolvedValue(
      withTotals((t) => {
        t.charges = { ...t.charges, cost: { min_minor: 850, max_minor: 850 } }
        t.charges.cost_unknown = 0
        t.charges.cost_entered = 2
      }),
    )
    const p = await line({ kind: 'charges' })
    expect(seen(p.element)).toMatch(/ · €8\.50 2 estimated · 2 costs entered/)
    expect(heard(p.element)).toMatch(/ · €8\.50 2 estimated · 2 costs entered/)
  })

  it('shows no cost without a currency, nor on the trips', async () => {
    fetchStats.mockResolvedValue({ ...totals, currency: null })
    expect(seen((await line({ kind: 'charges' })).element)).toMatch(/1 of unknown type$/)
    fetchStats.mockResolvedValue(totals)
    expect(seen((await line({ kind: 'trips' })).element)).not.toContain('€')
  })

  it('counts the events started in a filtered period', async () => {
    fetchStats.mockResolvedValue(totals)
    const p = await line({ kind: 'trips', from: '2026-09-28T00:00:00.000Z' })
    expect(p.text()).toMatch(/^3 trips started in the period · /)
    expect(fetchStats).toHaveBeenCalledWith(
      vehicle,
      expect.objectContaining({ from: '2026-09-28T00:00:00.000Z' }),
    )
  })

  it('tells what is unknown, never a zero in its place', async () => {
    fetchStats.mockResolvedValue(
      withTotals((t) => {
        t.trips = {
          ...t.trips,
          count: 1,
          reconstructed: 0,
          distance_unknown: 2,
          consumption_kwh_per_100km: null,
        }
        t.charges = { ...t.charges, count: 1, reconstructed: 0, estimated: 0, charger_kwh: 0 }
        t.charges.by_type = {
          ...t.charges.by_type,
          ac: { ...t.charges.by_type.ac, count: 0 },
          unknown: { ...t.charges.by_type.unknown, count: 0 },
        }
      }),
    )
    expect(plain((await line({ kind: 'trips' })).text())).toBe(
      '1 trip in all · 73 km · distance unknown for 2 trips · consumption unknown',
    )
    // No sum of nothing: every cost is unknown.
    expect(seen((await line({ kind: 'charges' })).element)).toBe(
      '1 charge in all energy unknown for 1 charge · cost unknown for 1 charge',
    )
  })

  it('says nothing without an event: the list tells it is empty', async () => {
    fetchStats.mockResolvedValue(empty)
    expect((await line({ kind: 'trips' })).exists()).toBe(false)
    expect((await line({ kind: 'charges' })).exists()).toBe(false)
  })

  it('tells when the totals cannot be read', async () => {
    fetchStats.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    expect((await line({ kind: 'trips' })).text()).toBe(
      'The totals of the period could not be loaded.',
    )
  })

  it('speaks French and Swedish', async () => {
    fetchStats.mockResolvedValue(totals)
    i18n.global.locale.value = 'fr'
    const fr = await line({ kind: 'charges', to: 'x' })
    expect(seen(fr.element)).toMatch(/^2 charges commencées dans la période · 50 kWh à la borne/)
    expect(seen(fr.element)).toMatch(/ · 5,24–5,79 € 2 estimées · coût inconnu pour 1 charge/)
    expect(heard(fr.element)).toMatch(
      / · de 5,24 € à 5,79 € 2 estimées · coût inconnu pour 1 charge/,
    )
    i18n.global.locale.value = 'sv'
    expect(plain((await line({ kind: 'trips' })).text())).toMatch(
      /^3 resor totalt · varav 1 rekonstruerad · 73 km/,
    )
  })

  it('splits the trips by purpose once one has a purpose, by distance and cost', async () => {
    const s = structuredClone(totals) as Stats
    s.trips_by_purpose.business = {
      count: 1,
      distance_km: 40,
      cost: { min_minor: 290, max_minor: 290 },
      cost_unknown: 0,
    }
    s.trips_by_purpose.none = {
      count: 2,
      distance_km: 33,
      cost: { min_minor: 0, max_minor: 0 },
      cost_unknown: 2,
    }
    fetchStats.mockResolvedValue(s)
    const { wrapper } = mountWith(PeriodTotals, { props: { vehicle, kind: 'trips' } })
    await flushPromises()
    const split = wrapper.find('.by-purpose')
    expect(plain(seen(split.element))).toBe('Business 40 km €2.90 · Unmarked 33 km')
    expect(split.findAll('.segment').map((e) => e.attributes('style'))).toEqual([
      expect.stringContaining('inline-size: 54.79'),
      expect.stringContaining('inline-size: 45.2'),
    ])
  })

  it('shows no split while no trip has a purpose, nor for the charges', async () => {
    fetchStats.mockResolvedValue(totals)
    const { wrapper } = mountWith(PeriodTotals, { props: { vehicle, kind: 'trips' } })
    await flushPromises()
    expect(wrapper.find('.by-purpose').exists()).toBe(false)
    const s = structuredClone(totals) as Stats
    s.trips_by_purpose.business.count = 1
    fetchStats.mockResolvedValue(s)
    const charges = mountWith(PeriodTotals, { props: { vehicle, kind: 'charges' } })
    await flushPromises()
    expect(charges.wrapper.find('.by-purpose').exists()).toBe(false)
  })
})
