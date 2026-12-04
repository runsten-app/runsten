import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Parked } from '@/entities/stats'
import { ApiError } from '@/shared/api'
import { ParkedStops } from '@/widgets/parked-stops'
import parked from '@fixtures/parked.json'
import { mountWith } from '@test/utils'

const { fetchParked } = vi.hoisted(() => ({ fetchParked: vi.fn() }))
vi.mock('@/entities/stats', async (original) => ({
  ...(await original<typeof import('@/entities/stats')>()),
  fetchParked,
}))

beforeEach(() => {
  fetchParked.mockReset()
})

const plain = (s = '') => s.replace(/\s+/g, ' ').trim()

async function stops(p: Parked | Error, all = false) {
  if (p instanceof Error) fetchParked.mockRejectedValue(p)
  else fetchParked.mockResolvedValue(p)
  const { wrapper } = mountWith(ParkedStops, {
    props: {
      vehicle: 'v1',
      from: 'a',
      to: 'b',
      all,
    },
  })
  await flushPromises()
  return wrapper
}

describe('ParkedStops', () => {
  it('lists each stop of the period, newest first, with the events around it', async () => {
    const w = await stops(parked as Parked)
    expect(fetchParked).toHaveBeenCalledWith('v1', { from: 'a', to: 'b' })
    // min_stop_s 0: every stop counts in the rate.
    expect(w.find('h2').text()).toBe('4 stops of 0 mins or more')
    const rows = w.findAll('tbody tr')
    expect(rows).toHaveLength(4)
    // The oldest: a charge, then 2 h 55 parked, nothing lost, at 8.5 °C.
    const last = rows[3]
    expect(plain(last?.find('.duration').text())).toBe('2.9 hours')
    expect(plain(last?.find('.loss').text())).toBe('0% 62% → 62% · 0 kWh')
    expect(plain(last?.find('.power').text())).toBe('0 W')
    expect(plain(last?.find('.temperature').text())).toBe('8.5°C')
    // Both ends, the end's date only when it differs.
    expect(plain(last?.find('th span').text())).toBe('28 Sept 2026, 04:00 → 06:55')
    const links = last?.findAll('th a') ?? []
    expect(links.map((a) => a.text())).toEqual(['after a charge', 'before a trip'])
    expect(links.map((a) => a.attributes('href'))).toEqual([
      '/vehicles/v1/charges/2026-09-28T04:00:00.000000Z',
      '/vehicles/v1/trips/2026-09-28T07:01:00.000000Z',
    ])
    // Days beyond a day, to a tenth, as a vampire drain tells them.
    const long = structuredClone(parked) as Parked
    const first = long.items[0]
    if (first) first.time_s = Math.round(3.7 * 86400)
    const days = await stops(long)
    expect(plain(days.find('tbody tr .duration').text())).toBe('3.7 days')
    // Unknown, never 0, where the state of charge is missing.
    expect(plain(rows[0]?.find('.loss').text())).toMatch(/^Unknown/)
    expect(plain(rows[0]?.find('.asleep').text())).toBe('0%')
    expect(plain(rows[1]?.find('.asleep').text())).toBe('100%')
    // Every stop is rated: no note on the short ones.
    expect(w.findAll('tr.short')).toHaveLength(0)
    expect(w.text()).not.toContain('not in the rate')
  })

  it('shows the stops of the rate only, as a vampire drain, and all of them when asked', async () => {
    const p = structuredClone(parked) as Parked
    p.min_stop_s = 3 * 3600
    for (const s of p.items) s.rated = s.time_s >= p.min_stop_s
    const w = await stops(p)
    expect(w.find('h2').text()).toBe('2 stops of 3 hrs or more')
    expect(w.findAll('tbody tr')).toHaveLength(2)
    expect(w.findAll('tr.short')).toHaveLength(0)

    const all = await stops(p, true)
    expect(all.find('h2').text()).toBe('4 stops')
    const short = all.findAll('tr.short')
    expect(short).toHaveLength(2)
    expect(short[0]?.find('.duration').text()).toContain('not in the rate')
    expect(plain(all.find('.note').text())).toMatch(
      /^A stop under 3 hrs counts in the period's loss/,
    )

    // None long enough: said, with the way to the others.
    for (const s of p.items) s.rated = false
    const none = await stops(p)
    expect(none.find('.none').text()).toBe('No stop of 3 hrs or more in this period.')
  })

  it('tells a long stop with the climate running, out of the rate, and how many', async () => {
    // The oldest stop, its loss known, and the newest, whose loss is unknown: in no rate
    // anyway, not counted, as the tile does not.
    const p = structuredClone(parked) as Parked
    for (const s of [p.items[3], p.items[0]]) {
      if (!s) continue
      s.climate_on = true
      s.rated = false
    }
    // Hidden with the short ones, but counted below the table.
    const w = await stops(p)
    expect(w.findAll('tbody tr')).toHaveLength(2)
    expect(plain(w.find('.note.climate').text())).toBe(
      "1 stop with the climate seen running (a night in the car, a pet left inside) counts in the period's loss, " +
        'not in the rate per day: it uses far more than the standby. Within 1 hr of either end the climate ' +
        'does not count: just after a drive, or preconditioning before the next.',
    )
    const all = await stops(p, true)
    const row = all.findAll('tbody tr')[3]
    expect(row?.classes()).toContain('short')
    expect(row?.find('.duration').text()).toContain('climate on, not in the rate')
    // A short stop's note is for the short ones only.
    expect(all.text()).not.toContain('A stop under')
  })

  it('says when there is no stop, or when they could not be read', async () => {
    const none = await stops({ ...(parked as Parked), items: [] })
    expect(none.find('.none').text()).toBe('No stop in this period.')
    const failed = await stops(new ApiError(500, 'internal', ''))
    expect(failed.find('.v-alert').text()).toBe('The stops could not be loaded.')
    const gone = await stops(new ApiError(404, 'not_found', ''))
    expect(gone.find('.v-alert').text()).not.toBe('The stops could not be loaded.')
  })
})
