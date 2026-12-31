import { flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import type { Stats } from '@/entities/stats'
import { TripDetails } from '@/widgets/trip-details'
import stats from '@fixtures/stats.json'
import completed from '@fixtures/trip-completed.json'
import imported from '@fixtures/trip-imported.json'
import trip from '@fixtures/trip.json'
import vehicle from '@fixtures/vehicle-model.json'
import track from '@fixtures/trip-track.json'
import page1 from '@fixtures/trips-page-1.json'
import { withMapTiles, withoutMapTiles } from '@test/mapMeta'
import { mountWith } from '@test/utils'

const { fetchTrip, fetchTripTrack, fetchStats, fetchVehicle } = vi.hoisted(() => ({
  fetchTrip: vi.fn(),
  fetchTripTrack: vi.fn(),
  fetchStats: vi.fn(),
  fetchVehicle: vi.fn(),
}))
vi.mock('@/entities/trip', async (original) => ({
  ...(await original<typeof import('@/entities/trip')>()),
  fetchTrip,
  fetchTripTrack,
}))
vi.mock('@/entities/stats', async (original) => ({
  ...(await original<typeof import('@/entities/stats')>()),
  fetchStats,
}))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  fetchVehicle,
}))

// month is the statistics of the trip's month: 16 kWh/100 km on average, 20 for the
// trips of 20 to 50 km.
function month(): Stats {
  const s = structuredClone(stats) as Stats
  s.totals.trips.consumption_kwh_per_100km = 16
  const band = s.trips_by_distance.bands[2]
  if (band) band.consumption_kwh_per_100km = 20
  return s
}

beforeEach(() => {
  fetchTrip.mockReset()
  fetchTripTrack.mockReset()
  fetchTripTrack.mockResolvedValue(track)
  fetchStats.mockReset()
  fetchStats.mockResolvedValue(month())
  fetchVehicle.mockReset()
  fetchVehicle.mockResolvedValue(vehicle)
})
afterEach(() => {
  i18n.global.locale.value = 'en'
  withoutMapTiles()
})

const plain = (s: string) => s.replace(/\s+/g, ' ').trim()

async function mounted(body: unknown) {
  if (body instanceof Error) fetchTrip.mockRejectedValue(body)
  else fetchTrip.mockResolvedValue(body)
  const { wrapper } = mountWith(TripDetails, { props: { vehicle: 'v1', id: 'x' } })
  await flushPromises()
  return wrapper
}

type Wrapper = Awaited<ReturnType<typeof mounted>>

// facts are the labels and values of a card.
function facts(w: Wrapper, card: string) {
  return Object.fromEntries(
    w.findAll(`.${card} .fact`).map((f) => [f.find('dt').text(), plain(f.find('.value').text())]),
  )
}

describe('TripDetails', () => {
  it('shows the bounds, the honest duration and the figures', async () => {
    const w = await mounted(trip)
    expect(w.find('h1').text()).toBe('Trip')
    expect(w.find('header').text()).toContain('Monday, 28 September')
    expect(facts(w, 'when')).toEqual({
      Start: '06:55–07:01',
      End: '07:40',
      Duration: '38–45 mins',
    })
    expect(facts(w, 'figures')).toEqual({
      Distance: '32 km',
      'Energy (estimated)': '6 kWh',
      'State of charge': '62% → 55%',
      Range: '248 km → 218 km',
      Odometer: '12,400 km → 12,432 km',
      'Outside temperature (average)': '8.5°C',
    })
    expect(w.find('.figures .note').text()).toContain('No meter is read.')
    expect(w.find('.reconstructed-note').exists()).toBe(false)
  })

  it('tells an imported trip, its exact times and the energy the app gave', async () => {
    const w = await mounted(imported)
    const note = w.find('.imported-note')
    expect(note.find('.imported').text()).toBe('Imported from Aximote')
    expect(note.text()).toContain("its times and figures are that source's own")
    expect(w.find('.reconstructed-note').exists()).toBe(false)
    expect(facts(w, 'when')).toEqual({ Start: '17:02', End: '17:41', Duration: '39 mins' })
    expect(w.find('.when .note').text()).toBe(
      'The times are those the source gave, to the minute or better: no range.',
    )
    expect(w.find('.figures .note').text()).toBe('The energy is the one the app gave.')
    // No temperature from the app: none said, not an Unknown.
    expect(facts(w, 'figures')).not.toHaveProperty('Outside temperature (average)')
    // Outside every place, the street the app named.
    expect(facts(w, 'positions')).toEqual({
      Start: 'Boulevard Vivier-Merle, Lyon',
      End: 'Rue de la République, Lyon',
    })
    expect(w.find('.imported-note').exists()).toBe(true)
  })

  it('tells a trip completed by a recording in the car, its exact times and levels', async () => {
    const w = await mounted(completed)
    const note = w.find('.completed-note')
    expect(note.text()).toContain('Completed by AAOS Logging')
    expect(note.text()).toContain("the distance stays the odometer's")
    expect(w.find('.imported-note').exists()).toBe(false)
    expect(facts(w, 'when')).toEqual({ Start: '06:58', End: '07:39', Duration: '41 mins' })
    expect(w.find('.when .note').text()).toBe(
      'The times are those the recording gave, to the minute or better: no range.',
    )
    expect(facts(w, 'figures')).toMatchObject({
      Distance: '32 km',
      Odometer: '12,400 km → 12,432 km',
      'State of charge': '81% → 74%',
      Range: '324 km → 296 km',
      'Energy (estimated)': '4.5 kWh',
    })
    // Its energy over the distance: 4.48 kWh over 32 km.
    expect(facts(w, 'consumption')['This trip (estimated)']).toBe('14 kWh/100 km')
    expect(w.find('.figures .note').text()).toBe(
      "The state of charge is the recording's, and the energy its change times the battery capacity. The statistics and the cost count Runsten's own readings.",
    )
  })

  it("keeps the trip's own levels when the recording has none", async () => {
    const w = await mounted({
      ...completed,
      completion: {
        ...completed.completion,
        start_soc_pct: null,
        end_soc_pct: null,
        energy_kwh: null,
      },
    })
    expect(facts(w, 'figures')).toMatchObject({ 'State of charge': '62% → 55%' })
    expect(w.find('.figures .note').text()).toContain('No meter is read.')
  })

  it('gives a reconstructed trip a recording completes its exact times', async () => {
    const w = await mounted({ ...completed, reconstructed: true })
    expect(w.find('.reconstructed-note').exists()).toBe(false)
    expect(w.find('.completed-note').exists()).toBe(true)
    expect(facts(w, 'when')).toEqual({ Start: '06:58', End: '07:39', Duration: '41 mins' })
  })

  it("reads the track of a completed trip where a map draws it, as an imported one's", async () => {
    withMapTiles()
    const w = await mounted(completed)
    expect(fetchTripTrack).toHaveBeenCalledWith('v1', 'x')
    expect(w.find('.positions .map-view').exists()).toBe(true)
    w.unmount()
  })

  it('names the place of a position, else gives its coordinates, with a link to OpenStreetMap', async () => {
    const w = await mounted(trip)
    expect(facts(w, 'positions')).toEqual({
      Start: 'Maison de Tante Agathe',
      End: '45.77970, 4.92700',
    })
    // The place's name keeps the coordinates under it.
    expect(w.find('.positions .coordinates').text()).toBe('45.76400, 4.83570')
    expect(w.find('.positions .place-link').attributes('href')).toBe(
      '/settings/places/5e1f0000-0000-4000-8000-000000000001',
    )
    // A position outside every place can become one.
    expect(w.find('.positions .create-place').attributes('href')).toBe(
      '/settings/places/new?lat=45.77970&lon=4.92700',
    )
    const osm = w.findAll('.positions a[target="_blank"]')
    expect(osm.map((a) => a.attributes('href'))).toEqual([
      'https://www.openstreetmap.org/?mlat=45.76400&mlon=4.83570#map=16/45.76400/4.83570',
      'https://www.openstreetmap.org/?mlat=45.77970&mlon=4.92700#map=16/45.77970/4.92700',
    ])
    expect(osm[0]?.attributes('rel')).toBe('noreferrer')
    expect(w.find('img').exists()).toBe(false)
  })

  it('names a position outside the places by its address, its coordinates under it', async () => {
    const w = await mounted({ ...trip, end_address: 'Avenue Roger Salengro, Villeurbanne' })
    expect(facts(w, 'positions')).toEqual({
      Start: 'Maison de Tante Agathe',
      End: 'Avenue Roger Salengro, Villeurbanne',
    })
    expect(w.findAll('.positions .coordinates').map((c) => c.text())).toEqual([
      '45.76400, 4.83570',
      '45.77970, 4.92700',
    ])
    // Still no place there: one can be created.
    expect(w.find('.positions .create-place').exists()).toBe(true)
  })

  it('leaves out the links to OpenStreetMap where a map shows the positions', async () => {
    withMapTiles()
    const w = await mounted(trip)
    expect(w.find('.positions .map-view').exists()).toBe(true)
    expect(w.findAll('.positions a[target="_blank"]')).toHaveLength(0)
    expect(w.find('.positions .create-place').exists()).toBe(true)
    w.unmount()
  })

  it("reads an imported trip's track only where a map draws it", async () => {
    let w = await mounted(imported)
    expect(fetchTripTrack).not.toHaveBeenCalled()
    w.unmount()
    withMapTiles()
    w = await mounted(trip)
    expect(fetchTripTrack).not.toHaveBeenCalled()
    w.unmount()
    w = await mounted(imported)
    expect(fetchTripTrack).toHaveBeenCalledWith('v1', 'x')
    expect(w.find('.positions .map-view').exists()).toBe(true)
    w.unmount()
  })

  it('draws the ends alone for an imported trip without a track', async () => {
    withMapTiles()
    fetchTripTrack.mockRejectedValue(new ApiError(404, 'not_found', ''))
    const w = await mounted(imported)
    expect(fetchTripTrack).toHaveBeenCalled()
    expect(w.find('.positions .map-view').exists()).toBe(true)
    expect(w.find('.v-alert[type="error"]').exists()).toBe(false)
    w.unmount()
  })

  it("keeps the vehicle's own figures apart, for comparison", async () => {
    const w = await mounted(trip)
    const card = w.find('.vehicle-reported')
    expect(card.find('.v-card-title').text()).toBe('Reported by the vehicle (for comparison)')
    expect(facts(w, 'vehicle-reported')).toEqual({
      'Trip meter': '32.2 km',
      Consumption: '18.1 kWh/100 km',
    })
    expect(card.find('.note').text()).toContain('unknown')
  })

  it("sets the trip's consumption beside its month's, and that of trips of its length", async () => {
    const w = await mounted(trip)
    // 6 kWh over 32 km, started on 28 September: the month's statistics, in the reader's
    // time zone (UTC here), totals only.
    expect(fetchStats).toHaveBeenCalledWith('v1', {
      from: '2026-09-01T00:00:00.000Z',
      to: '2026-10-01T00:00:00.000Z',
      tz: 'UTC',
      bucket: undefined,
    })
    expect(facts(w, 'consumption')).toEqual({
      'This trip (estimated)': '18.8 kWh/100 km',
      'Average of September': '16 kWh/100 km',
      'Trips 20 to 50 km in September': '20 kWh/100 km',
    })
    expect(w.findAll('.consumption .gap').map((g) => plain(g.text()))).toEqual([
      '+17% for this trip',
      '-6% for this trip',
    ])
    const link = w.find('.consumption .stats-link')
    expect(plain(link.text())).toBe('See the statistics of September')
    expect(link.attributes('href')).toBe('/vehicles/v1/stats?from=2026-09-01&to=2026-09-30')
  })

  function hybridCar() {
    fetchVehicle.mockResolvedValue({
      ...vehicle,
      model: { ...vehicle.model, powertrain: 'plugin_hybrid' },
    })
    const s = month()
    s.totals.trips.consumption_kwh_per_100km = null
    s.totals.trips.fuel = {
      litres: 40,
      unknown: 0,
      l_per_100km: 5,
      electric: { count: 2, distance_km: 40, consumption_kwh_per_100km: 20 },
    }
    fetchStats.mockResolvedValue(s)
  }

  it("tells a plug-in hybrid's trip the fuel it burned, and its month's average", async () => {
    hybridCar()
    const w = await mounted({ ...trip, fuel: { litres: 1.92, error_l: 0.2, electric: false } })
    expect(facts(w, 'consumption')).toEqual({
      'Fuel burned': '1.9 l',
      'Fuel consumption': '6 l/100 km',
      'Average of September': '5 l/100 km',
    })
    // The month's counts the battery's kilometres: no gap is made of it.
    expect(w.find('.consumption .gap').exists()).toBe(false)
    expect(w.find('.consumption .note').text()).toBe(
      "From the car's trip meter, over the whole distance, whatever part the battery drove.",
    )
    expect(w.find('.consumption .stats-link').exists()).toBe(true)
  })

  it('keeps two decimals below a litre, and no average over no distance', async () => {
    hybridCar()
    const w = await mounted({
      ...trip,
      distance_km: null,
      fuel: { litres: 0.45, error_l: 0.2, electric: false },
    })
    expect(facts(w, 'consumption')).toEqual({ 'Fuel burned': '0.45 l' })
  })

  it('tells a trip on the battery alone as an electric one, without its fuel', async () => {
    hybridCar()
    const w = await mounted({ ...trip, fuel: { litres: 0.04, error_l: 0.02, electric: true } })
    expect(w.find('.battery-alone').text()).toBe('Driven on the battery alone')
    expect(facts(w, 'consumption')).toEqual({
      'This trip (estimated)': '18.8 kWh/100 km',
      'Average of September': '20 kWh/100 km',
    })
    expect(w.find('.consumption .gap').text()).toBe('-6% for this trip')
  })

  it.each([
    [
      'volvo',
      false,
      "the car's trip meter was not read around this trip, or covers something else than it",
    ],
    ['volvo', true, 'the application it was imported from does not tell it'],
    ['tesla', false, 'the source of its data does not tell it'],
  ])('says why a fuel is unknown (%s, imported %s)', async (source, isImported, why) => {
    hybridCar()
    const w = await mounted({ ...trip, sources: [source], imported: isImported, fuel: null })
    const card = w.find('.consumption')
    expect(card.find('.fuel-unknown').text()).toBe(
      `The trip's fuel is unknown: ${why}. No electric consumption is estimated for it either.`,
    )
    expect(card.find('dl').exists()).toBe(false)
    expect(card.find('.stats-link').exists()).toBe(false)
  })

  it('dates a trip first seen after a night out of reach by the morning, and its month', async () => {
    // Last read at rest on the evening of 30 September, first seen driving on the
    // morning of 1 October.
    const w = await mounted({
      ...trip,
      start: { after: '2026-09-30T21:49:00Z', before: '2026-10-01T04:58:00Z' },
      end: { after: '2026-10-01T04:59:00Z', before: '2026-10-01T05:00:00Z' },
    })
    expect(w.find('header').text()).toContain('Thursday, 1 October 2026')
    // Its earliest start, on the day before, is told with its date.
    expect(facts(w, 'when').Start).toContain('30 Sept 2026')
    expect(facts(w, 'consumption')['Average of October']).toBe('16 kWh/100 km')
  })

  it('shows no consumption until the vehicle tells its powertrain', async () => {
    fetchVehicle.mockReturnValue(new Promise(() => {}))
    expect((await mounted(trip)).find('.consumption').exists()).toBe(false)
    fetchVehicle.mockRejectedValue(new ApiError(500, 'internal', 'failed'))
    expect((await mounted(trip)).find('.consumption').exists()).toBe(false)
  })

  it('compares a reconstructed trip with the month only: it may hold several', async () => {
    const w = await mounted({ ...trip, reconstructed: true, energy_kwh: null })
    expect(facts(w, 'consumption')).toEqual({
      'This trip (estimated)': 'Unknown',
      'Average of September': '16 kWh/100 km',
    })
    expect(w.find('.consumption .gap').exists()).toBe(false)
  })

  it('tells a reconstructed trip: one interval, no duration, unknowns', async () => {
    const w = await mounted(page1.items[1])
    const note = w.find('.reconstructed-note')
    expect(note.find('.event-when').text()).toBe('Happened between 12:00 and 13:00')
    expect(note.find('.reconstructed').exists()).toBe(true)
    expect(note.text()).toContain('revealed by the odometer or the state of charge')
    expect(w.find('.when').exists()).toBe(false)
    expect(w.text()).not.toContain('Duration')
    expect(facts(w, 'figures')).toMatchObject({
      Distance: '8 km',
      'Energy (estimated)': 'Unknown',
      'State of charge': 'Unknown',
    })
    expect(facts(w, 'positions')).toEqual({ Start: 'Unknown', End: 'Unknown' })
    expect(w.findAll('.positions a')).toHaveLength(0)
    expect(facts(w, 'vehicle-reported')).toEqual({
      'Trip meter': 'Unknown',
      Consumption: 'Unknown',
    })
  })

  it('speaks the chosen language', async () => {
    i18n.global.locale.value = 'fr'
    const w = await mounted(trip)
    expect(w.find('header').text()).toContain('lundi 28 septembre 2026')
    expect(facts(w, 'when')).toEqual({
      Début: '06:55 – 07:01',
      Fin: '07:40',
      Durée: '38–45 min',
    })
  })

  it.each([
    [new ApiError(404, 'not_found', ''), 'This trip does not exist.'],
    [new ApiError(500, 'internal', ''), 'The trip could not be loaded. Try again in a moment.'],
  ])('tells a failure (%s)', async (e, message) => {
    const w = await mounted(e)
    expect(w.find('.v-alert').text()).toBe(message)
    expect(w.find('article').exists()).toBe(false)
  })

  // Each card is a section of the page, under its <h1>.
  it('titles its cards with headings', async () => {
    const w = await mounted(trip)
    expect(w.findAll('.v-card-title').map((h) => [h.element.tagName, h.text()])).toEqual([
      ['H2', 'Purpose'],
      ['H2', 'When'],
      ['H2', 'Figures'],
      ['H2', 'Consumption'],
      ['H2', 'Positions'],
      ['H2', 'Reported by the vehicle (for comparison)'],
    ])
  })
})
