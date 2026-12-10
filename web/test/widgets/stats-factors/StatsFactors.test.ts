import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { ConsumptionFactors } from '@/entities/stats'
import { ApiError } from '@/shared/api'
import { StatsFactors } from '@/widgets/stats-factors'
import fixture from '@fixtures/consumption-factors.json'
import { mountWith } from '@test/utils'

const { fetchConsumptionFactors } = vi.hoisted(() => ({ fetchConsumptionFactors: vi.fn() }))
vi.mock('@/entities/stats', async (original) => ({
  ...(await original<typeof import('@/entities/stats')>()),
  fetchConsumptionFactors,
}))

beforeEach(() => {
  fetchConsumptionFactors.mockReset()
})

const factors = fixture as ConsumptionFactors
const plain = (s = '') => s.replace(/\s+/g, ' ').trim()
const props = { vehicle: 'v1', from: 'a', to: 'b' }

async function card(r: unknown) {
  fetchConsumptionFactors.mockResolvedValue(r)
  const { wrapper } = mountWith(StatsFactors, { props })
  await flushPromises()
  return wrapper
}

// line is what a line of the explanation tells: its label and notes, its figure and its
// interval, and the tone of its bar.
function line(w: Awaited<ReturnType<typeof card>>, key: string) {
  const l = w.find(`.line.${key}`)
  return {
    label: [l.find('.name'), ...l.findAll('.label .note')].map((n) => plain(n.text())),
    figure: l.find('.figure .value').exists() ? plain(l.find('.figure .value').text()) : '',
    figureNotes: l.findAll('.figure .note').map((n) => plain(n.text())),
    cost: l.classes('cost'),
    gain: l.classes('gain'),
    none: l.classes('none'),
    bar: l.find('.bar').exists(),
    whisker: l.find('.whisker').exists(),
  }
}

// with returns the fixture with some of its factors changed.
function withFactors(
  change: Partial<Record<string, Partial<ConsumptionFactors['factors'][number]>>>,
  rest: Partial<ConsumptionFactors> = {},
): ConsumptionFactors {
  const r = structuredClone(factors)
  r.factors = r.factors.map((x) => ({ ...x, ...change[x.factor] }))
  return { ...r, ...rest }
}

describe('StatsFactors', () => {
  it("reads the period, and adds up each factor's cost or gain from the usual consumption to the period's", async () => {
    const w = await card(factors)
    expect(fetchConsumptionFactors).toHaveBeenCalledWith('v1', { from: 'a', to: 'b' })
    expect(w.find('h2').text()).toBe('What weighed on the consumption')
    const guide = w.find('a.guide')
    expect(guide.attributes('href')).toBe(
      'https://runsten.app/docs/guide/statistics#what-weighed-on-the-consumption',
    )
    expect(guide.attributes('rel')).toBe('noreferrer')
    const keys = w.findAll('.line').map((l) => l.classes()[1])
    // Trip length and speed offset each other: one line, with their joint interval.
    expect(keys).toEqual(['total', 'cold', 'heat', 'trip-length-and-speed', 'rest', 'total'])
    expect(plain(w.find('.usual').text())).toBe('Usual for this vehicle 20.4 kWh/100 km')
    expect(plain(w.find('.actual').text())).toBe('This period 23.6 kWh/100 km')
    expect(line(w, 'cold')).toEqual({
      label: ['The cold (and the season)', '-1.8°C on average, 9.4°C usually'],
      figure: '+3.1 kWh/100 km',
      figureNotes: ['Between +3.0 and +3.3 kWh/100 km, 9 times out of 10'],
      cost: true,
      gain: false,
      none: false,
      bar: true,
      whisker: true,
    })
    // An interval holding zero: no visible effect, drawn in the neutral tone, never hidden.
    expect(line(w, 'heat')).toMatchObject({
      figure: '0.0 kWh/100 km',
      figureNotes: ['No visible effect', 'Between -0.1 and 0.0 kWh/100 km, 9 times out of 10'],
      none: true,
      bar: true,
    })
    expect(line(w, 'trip-length-and-speed')).toMatchObject({
      label: [
        'Trip length and speed',
        'Trips of 33 km, 31 km usually',
        '63 km/h on average, 62 km/h usually',
        // The length reads 0.0: offsetting nothing, as shown.
        'Length: 0.0 kWh/100 km, speed: +0.1 kWh/100 km.',
      ],
      figure: '+0.1 kWh/100 km',
      figureNotes: ['Between +0.1 and +0.2 kWh/100 km, 9 times out of 10'],
      cost: true,
    })
    // The rest has no interval.
    expect(line(w, 'rest')).toMatchObject({
      label: [
        'The rest',
        'The driving, the load, the wind, the climbs: what the factors do not tell.',
      ],
      figure: '-0.1 kWh/100 km',
      figureNotes: [],
      gain: true,
      whisker: false,
    })
    expect(plain(w.find('.basis').text())).toBe(
      "Over the period's 17 usable trips, against 269 trips over the 24 months before its end.",
    )
  })

  it('draws every bar on one scale, zero in the middle, the widest interval to an end', async () => {
    const w = await card(factors)
    const style = (key: string, part: string) =>
      (w.find(`.line.${key} .${part}`).element as HTMLElement).style
    // The cold's high end, 3.305, is the widest: it reaches the right end.
    const cold = style('cold', 'whisker')
    expect(parseFloat(cold.insetInlineStart) + parseFloat(cold.inlineSize)).toBeCloseTo(100)
    // A gain goes left of the middle, up to it.
    const rest = style('rest', 'effect')
    expect(parseFloat(rest.insetInlineStart) + parseFloat(rest.inlineSize)).toBeCloseTo(50)
    expect(parseFloat(style('cold', 'effect').insetInlineStart)).toBeCloseTo(50)
    // The bar only draws the figure beside it.
    expect(w.find('.line.cold .bar').attributes('aria-hidden')).toBe('true')
  })

  it('tells trip length and speed apart when they do not offset each other', async () => {
    const r = structuredClone(factors)
    r.trip_length_and_speed = r.trip_length_and_speed && {
      ...r.trip_length_and_speed,
      offset: false,
    }
    const w = await card(r)
    expect(w.findAll('.line').map((l) => l.classes()[1])).toEqual([
      'total',
      'cold',
      'heat',
      'trip_length',
      'speed',
      'rest',
      'total',
    ])
    expect(line(w, 'trip_length').label).toEqual(['Trip length', 'Trips of 33 km, 31 km usually'])
    expect(line(w, 'speed').figure).toBe('+0.1 kWh/100 km')
    // Significant, but reading 0.0: neither a cost nor a gain, and its interval, whose
    // ends read alike, not said.
    expect(line(w, 'trip_length')).toMatchObject({
      figure: '0.0 kWh/100 km',
      figureNotes: [],
      none: true,
      gain: false,
    })
  })

  it('says both offset each other when neither reads 0.0', async () => {
    const r = structuredClone(factors)
    r.factors = r.factors.map((x) =>
      x.factor === 'trip_length' ? { ...x, effect_kwh_per_100km: -0.62 } : x,
    )
    const w = await card(r)
    expect(line(w, 'trip-length-and-speed').label.at(-1)).toBe(
      'Length: -0.6 kWh/100 km, speed: +0.1 kWh/100 km; they offset each other.',
    )
  })

  it('tells the outside temperature once, under the cold', async () => {
    const w = await card(factors)
    expect(line(w, 'heat').label).toEqual(['The heat (air conditioning)'])
  })

  it("names the start of the history the account sees, when it shortens the fit's window", async () => {
    let w = await card(factors)
    expect(w.find('.history').exists()).toBe(false)
    const r = structuredClone(factors)
    r.fit.from = '2025-07-01T00:00:00Z'
    r.fit.trips = 1534
    w = await card(r)
    expect(w.find('.history').text()).toBe(
      'Fitted on the history shown only, from Tuesday, 1 July 2025.',
    )
    // Every count in the reader's language.
    expect(plain(w.find('.basis').text())).toBe(
      "Over the period's 17 usable trips, against 1,534 trips over the 24 months before its end.",
    )
    w = await card({
      ...r,
      status: 'not_enough_trips',
      fit: { ...r.fit, trips: 64 },
      usual_kwh_per_100km: null,
      actual_kwh_per_100km: null,
      rest_kwh_per_100km: null,
      trip_length_and_speed: null,
    })
    expect(w.find('.history').exists()).toBe(true)
  })

  it('says too few trips tell the outside temperature once, for the cold and the heat', async () => {
    const untold = {
      status: 'not_told' as const,
      effect_kwh_per_100km: null,
      low_kwh_per_100km: null,
      high_kwh_per_100km: null,
      significant: false,
      period_mean: null,
      usual_mean: null,
    }
    const w = await card(withFactors({ cold: untold, heat: untold }))
    expect(w.find('.line.cold').exists()).toBe(false)
    expect(line(w, 'temperature')).toMatchObject({
      label: [
        'The cold and the heat',
        "Too few of this vehicle's trips tell the outside temperature: it stays in the rest.",
      ],
      figure: '',
      bar: false,
    })
  })

  it('says why a factor has no weight yet: its trips do not vary enough in it', async () => {
    const flat = {
      status: 'not_enough_variety' as const,
      effect_kwh_per_100km: null,
      low_kwh_per_100km: null,
      high_kwh_per_100km: null,
      significant: false,
    }
    const w = await card(
      withFactors({ heat: flat, trip_length: flat, speed: flat }, { trip_length_and_speed: null }),
    )
    expect(line(w, 'heat')).toMatchObject({
      label: [
        'The heat (air conditioning)',
        'Too few trips yet above and below 25 °C to tell it: it stays in the rest.',
      ],
      bar: false,
    })
    expect(line(w, 'trip_length').label).toEqual([
      'Trip length',
      'Too few trips yet under 10 km and over 20 km to tell it: it stays in the rest.',
    ])
    expect(line(w, 'speed').label).toEqual([
      'Speed',
      "The trips' speeds vary too little yet to tell it: it stays in the rest.",
    ])
    const cold = await card(withFactors({ cold: flat }))
    expect(line(cold, 'cold').label).toEqual([
      'The cold (and the season)',
      'Too few trips yet below and above 15 °C to tell it: it stays in the rest.',
    ])
    const untold = await card(withFactors({ cold: { ...flat, status: 'not_told' } }))
    expect(line(untold, 'cold').label).toEqual([
      'The cold (and the season)',
      "Too few of this vehicle's trips tell it: it stays in the rest.",
    ])
  })

  it('names the trips left out of the period', async () => {
    const r = structuredClone(factors)
    r.period.trips_total = 21
    const w = await card(r)
    expect(plain(w.find('.basis').text())).toBe(
      "Over the period's 17 usable trips out of 21, against 269 trips over the 24 months before its end.",
    )
  })

  it('says how many trips it has, below the trips the fit needs', async () => {
    const w = await card({
      ...factors,
      status: 'not_enough_trips',
      fit: { ...factors.fit, trips: 64 },
      usual_kwh_per_100km: null,
      actual_kwh_per_100km: null,
      rest_kwh_per_100km: null,
      trip_length_and_speed: null,
    })
    expect(plain(w.find('.not-enough').text())).toBe(
      "Not enough trips yet: 64 of the 100 usable trips it needs over the 24 months before the period's end.",
    )
    const meter = w.find('[role="meter"]')
    expect(meter.attributes('aria-label')).toBe('Usable trips')
    expect(meter.attributes('aria-valuenow')).toBe('64')
    expect(w.find('.usable').text()).toMatch(/^A trip counts from 2 km/)
    expect(w.find('.lines').exists()).toBe(false)
  })

  it('says the period has too few trips to tell', async () => {
    const w = await card({
      ...factors,
      status: 'not_enough_trips_in_period',
      period: { ...factors.period, trips: 4, distance_km: 37.5 },
      usual_kwh_per_100km: null,
      actual_kwh_per_100km: null,
      rest_kwh_per_100km: null,
      trip_length_and_speed: null,
    })
    expect(plain(w.find('.not-enough').text())).toBe(
      'Too few trips in this period to tell: 4 usable trips over 38 km, where it takes 10 usable trips over 100 km.',
    )
    expect(w.find('[role="meter"]').exists()).toBe(false)
  })

  it('shows nothing for a plug-in hybrid, which has no consumption', async () => {
    const w = await card({ ...factors, status: 'no_consumption' })
    expect(w.find('.stats-factors').exists()).toBe(false)
  })

  it('says so when it cannot be read', async () => {
    fetchConsumptionFactors.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    const { wrapper } = mountWith(StatsFactors, { props })
    await vi.waitFor(() =>
      expect(wrapper.find('.v-alert').text()).toBe(
        'What weighed on the consumption could not be loaded.',
      ),
    )
  })
})
