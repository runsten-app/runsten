import { flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { h, reactive } from 'vue'
import { ApiError } from '@/shared/api'
import { i18n, type Locale } from '@/shared/i18n'
import { VehicleState } from '@/widgets/vehicle-state'
import charging from '@fixtures/charging.json'
import health from '@fixtures/health.json'
import state from '@fixtures/state.json'
import fuel from '@fixtures/state-fuel.json'
import unknown from '@fixtures/state-unknown.json'
import vehicle from '@fixtures/vehicle-model.json'
import vehicles from '@fixtures/vehicles.json'
import { mountWith } from '@test/utils'

const { fetchVehicle, fetchVehicleState, fetchChargeInProgress, fetchHealth, fetchTrips } =
  vi.hoisted(() => ({
    fetchVehicle: vi.fn(),
    fetchVehicleState: vi.fn(),
    fetchChargeInProgress: vi.fn(),
    fetchHealth: vi.fn(),
    fetchTrips: vi.fn(),
  }))
vi.mock('@/entities/trip', async (original) => ({
  ...(await original<typeof import('@/entities/trip')>()),
  fetchTrips,
}))
vi.mock('@/entities/health', async (original) => ({
  ...(await original<typeof import('@/entities/health')>()),
  fetchHealth,
}))
vi.mock('@/entities/charge', async (original) => ({
  ...(await original<typeof import('@/entities/charge')>()),
  fetchChargeInProgress,
}))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  fetchVehicle,
  fetchVehicleState,
}))

const noVariant = { ...vehicle, model: { ...vehicle.model, variant: null } }

// Three and a half minutes after the latest reading of the fixture.
const now = Date.parse('2026-09-28T19:06:30Z')

beforeEach(() => {
  fetchVehicleState.mockReset()
  fetchVehicle.mockReset()
  fetchVehicle.mockResolvedValue(noVariant)
  fetchChargeInProgress.mockReset()
  fetchChargeInProgress.mockResolvedValue(null)
  fetchHealth.mockReset()
  fetchHealth.mockResolvedValue({ ...health, tyres: null })
  fetchTrips.mockReset()
  fetchTrips.mockResolvedValue({ items: [], next_cursor: null })
  vi.useFakeTimers({ now, toFake: ['Date'] })
})
afterEach(() => {
  vi.useRealTimers()
  i18n.global.locale.value = 'en'
})

const plain = (s: string) => s.replace(/\s+/g, ' ').trim()

async function mounted(body: unknown) {
  fetchVehicleState.mockResolvedValue(body)
  const { wrapper } = mountWith(VehicleState, { props: { vehicle: state.vehicle_id } })
  await flushPromises()
  return wrapper
}

// reading finds the item of a label, and returns its value and details.
function reading(w: Awaited<ReturnType<typeof mounted>>, label: string) {
  const item = w.findAll('.reading').find((r) => r.find('dt').text() === label)
  if (!item) throw new Error(`no reading ${label}`)
  return {
    value: plain(item.find('.value').text()),
    details: plain(item.find('.details').exists() ? item.find('.details').text() : ''),
    stale: item.classes().includes('stale'),
  }
}

// provenance is what a tile (or the stage's battery) says once of its values: when checked
// and since when.
function provenance(w: Awaited<ReturnType<typeof mounted>>, title: string) {
  const tile = w.findAll('.v-card, .battery').find((c) => c.find('h2').text().startsWith(title))
  if (!tile) throw new Error(`no tile ${title}`)
  const own = tile.findAll('.details').filter((d) => !d.element.closest('.reading'))
  return own.map((d) => plain(d.text())).join(' | ')
}

describe('VehicleState', () => {
  it('leads to the charge in progress, live', async () => {
    fetchChargeInProgress.mockResolvedValue(charging.charge)
    const w = await mounted(state)
    expect(fetchChargeInProgress).toHaveBeenCalledWith(state.vehicle_id)
    expect(w.find('a.charge-link').attributes('href')).toBe(
      `/vehicles/${state.vehicle_id}/charges/${charging.charge?.id}`,
    )
  })

  // Unplugged, there can be none: nothing is asked.
  it('asks for no charge in progress of a vehicle unplugged', async () => {
    const w = await mounted(unknown)
    expect(fetchChargeInProgress).not.toHaveBeenCalled()
    expect(w.find('a.charge-link').exists()).toBe(false)
  })

  it('shows each value with its freshness', async () => {
    const w = await mounted(state)
    expect(plain(w.text())).toContain('Last checked 3 min ago')
    // The headline says the check and its time once: a tile read with it says nothing more.
    expect(provenance(w, 'Battery')).toBe('')
    expect(reading(w, 'State of charge')).toEqual({ value: '64%', details: '', stale: false })
    expect(reading(w, 'Range').value).toBe('256 km')
    expect(reading(w, 'Odometer')).toMatchObject({ value: '12,473 km', stale: false })
    // The mode's pill says the engine: no value repeats it.
    expect(() => reading(w, 'Engine')).toThrow()
    // Read once a day: not stale after 14 hours.
    expect(reading(w, 'Battery capacity')).toMatchObject({ value: '78 kWh', stale: false })
    expect(reading(w, 'Battery capacity').details).toBe('since 05:00')
    // Without a map, the coordinates are a value of the vehicle's tile: read with it, nothing of
    // their own. The tile holds since before the headline's time: said.
    expect(reading(w, 'Last position')).toEqual({
      value: '45.76400, 4.83570',
      details: '',
      stale: false,
    })
    expect(provenance(w, 'Vehicle')).toBe('since 17:30')
  })

  it('puts a charge in progress forward, in a tile of its own', async () => {
    const w = await mounted(state)
    expect(plain(w.find('.mode').text())).toBe('Charging')
    const tile = w.find('.v-card[data-test="charging"]')
    expect(tile.find('h2').text()).toContain('Charging')
    // The status is the tile's pill, named for a screen reader.
    const status = tile.find('.charging-status')
    expect(plain(status.text())).toBe('Status: Charging')
    expect(status.classes()).toContain('status-pill--success')
    expect(reading(w, 'Power').value).toBe('7.4 kW')
    expect(reading(w, 'Type').value).toBe('AC')
    expect(reading(w, 'Cable').value).toBe('Connected')
    // An icon leads the labels looked for at a glance, hidden from a screen reader.
    const cable = w.findAll('.reading').find((r) => r.find('dt').text() === 'Cable')
    expect(cable?.find('dt .label-icon').attributes('aria-hidden')).toBe('true')
    // The target is the bar's, said once.
    expect(() => reading(w, 'Target')).toThrow()
    expect(plain(w.find('.under-bar .target').text())).toBe('Target 80%')
  })

  // The details a car tells of its charge, read with the power.
  const details = (more: object) => {
    const at = state.charging.power_w
    return {
      ...state,
      charging: {
        ...state.charging,
        current_a: { ...at, value: 16 },
        voltage_v: { ...at, value: 229 },
        phases: { ...at, value: 3 },
        current_limit_a: { ...at, value: 16 },
        time_left: { ...at, value: { duration_s: 5700, to: 'target' } },
        ...more,
      },
    }
  }

  it('says what flows, when the charge ends and the limit, as the car tells them', async () => {
    const w = await mounted(details({}))
    expect(plain(w.find('.electricity').text())).toBe('16 A × 229 V × 3 phases')
    // From the car's own time of the estimate, 19:02.
    expect(reading(w, 'Target reached at').value).toBe('20:37')
    expect(reading(w, 'Current limit').value).toBe('16 A')
  })

  it('says a charge full as the car does, and only what it tells', async () => {
    const at = state.charging.power_w
    const w = await mounted(
      details({
        voltage_v: null,
        phases: null,
        current_limit_a: null,
        time_left: { ...at, value: { duration_s: 600, to: 'full' } },
      }),
    )
    expect(plain(w.find('.electricity').text())).toBe('16 A')
    expect(reading(w, 'Full at').value).toBe('19:12')
    expect(() => reading(w, 'Current limit')).toThrow()
  })

  it('says nothing of a current that does not flow, nor a time left out of a charge', async () => {
    const at = state.charging.power_w
    const w = await mounted(details({ current_a: { ...at, value: 0 } }))
    expect(w.find('.electricity').exists()).toBe(false)
    const idle = await mounted(
      details({ status: { ...state.charging.status, value: 'discharging' } }),
    )
    expect(idle.find('.time-left').exists()).toBe(false)
  })

  it('says when a charge ends where only its power says it runs', async () => {
    const w = await mounted(details({ status: null }))
    expect(reading(w, 'Target reached at').value).toBe('20:37')
  })

  it.each(['done', 'idle', 'scheduled'])(
    'says a charge %s small in its tile, beside the battery',
    async (value) => {
      const parked = {
        ...state,
        charging: { ...state.charging, status: { ...state.charging.status, value } },
      }
      const w = await mounted(parked)
      const tile = w.find('.v-card[data-test="charging"]')
      expect(tile.find('h2').text()).toContain('Charging')
      // Idle says nothing worth a pill; done or scheduled does.
      const pill = tile.find('.charging-status')
      if (value === 'idle') expect(pill.exists()).toBe(false)
      else expect(plain(pill.text())).toMatch(/^Status: /)
      expect(reading(w, 'Cable').value).toBe('Connected')
      expect(reading(w, 'Type').value).toBe('AC')
      // No power to tell while nothing charges, the target under the bar only.
      expect(() => reading(w, 'Power')).toThrow()
      expect(() => reading(w, 'Target')).toThrow()
    },
  )

  it('keeps the target in the tile where no state of charge draws a bar', async () => {
    const parked = {
      ...state,
      soc_pct: null,
      charging: { ...state.charging, status: { ...state.charging.status, value: 'done' } },
    }
    const w = await mounted(parked)
    expect(reading(w, 'Target').value).toBe('80%')
    expect(provenance(w, 'Charging')).toBe('')
  })

  it('takes a power above zero without a status for a charge, not a zero one', async () => {
    const power = (value: number) => ({
      ...state,
      charging: {
        ...state.charging,
        status: null,
        power_w: { ...state.charging.cable, value },
      },
    })
    let w = await mounted(power(7400))
    expect(reading(w, 'Power').value).toBe('7.4 kW')
    w.unmount()
    w = await mounted(power(0))
    expect(w.find('.v-card[data-test="charging"]').exists()).toBe(true)
    expect(() => reading(w, 'Power')).toThrow()
  })

  it('dates the tile by the values it shows, not by a power it does not', async () => {
    const at = (t: string) => ({ reported_at: null, fetched_at: t, checked_at: t })
    const w = await mounted({
      ...state,
      charging: {
        ...state.charging,
        status: { ...at('2026-09-28T18:00:00Z'), value: 'done' },
        power_w: { ...at('2026-09-28T12:00:00Z'), value: 0 },
      },
    })
    const tile = w.find('.v-card[data-test="charging"]')
    const times = tile
      .findAll('.details time')
      .filter((t) => !t.element.closest('.reading'))
      .map((t) => t.attributes('datetime'))
    expect(times).toEqual(['2026-09-28T18:00:00Z'])
  })

  it.each(['discharging', 'error'])('shows the power of a charge %s', async (value) => {
    const w = await mounted({
      ...state,
      charging: { ...state.charging, status: { ...state.charging.status, value } },
    })
    expect(reading(w, 'Power').value).toBeTruthy()
  })

  it('tells a charge type the car says is none from an unknown one', async () => {
    const none = {
      ...state,
      charging: { ...state.charging, type: { ...state.charging.type, value: 'none' } },
    }
    expect(reading(await mounted(none), 'Type').value).toBe('None')
    i18n.global.locale.value = 'fr'
    expect(reading(await mounted(none), 'Type').value).toBe('Aucun')
  })

  it('tells an unknown power during a charge', async () => {
    const charging = { ...state, charging: { ...state.charging, power_w: null } }
    expect(reading(await mounted(charging), 'Power').value).toBe('Unknown')
    i18n.global.locale.value = 'fr'
    expect(reading(await mounted(charging), 'Puissance').value).toBe('Inconnu')
  })

  it('links to OpenStreetMap, nowhere else, only on a click', async () => {
    const w = await mounted(state)
    const link = w.find('a[target="_blank"]')
    expect(link.attributes('href')).toBe(
      'https://www.openstreetmap.org/?mlat=45.76400&mlon=4.83570#map=16/45.76400/4.83570',
    )
    expect(link.attributes('rel')).toBe('noreferrer')
    expect(link.text()).toBe('Open in OpenStreetMap')
    expect(w.findAll('img, iframe')).toHaveLength(0)
  })

  it('marks the readings older than two hours as stale', async () => {
    vi.setSystemTime(Date.parse('2026-09-28T21:10:00Z'))
    const w = await mounted(state)
    expect(reading(w, 'State of charge')).toMatchObject({ stale: true })
    // The headline says it once: no tile repeats it.
    expect(provenance(w, 'Battery')).toBe('')
    expect(reading(w, 'Battery capacity').stale).toBe(false)
    expect(w.find('time').text()).toBe('Last checked 2 hr ago')
    expect(w.findAll('.v-chip').map((c) => c.text())).toContain('stale')
  })

  it('says the check of a tile stale while the headline is not', async () => {
    // The odometer was checked at 19:00, the state at 19:03: two hours after the first only.
    vi.setSystemTime(Date.parse('2026-09-28T21:01:30Z'))
    const w = await mounted(state)
    expect(w.find('[data-test="headline"] .v-chip').exists()).toBe(false)
    expect(provenance(w, 'Vehicle')).toMatch(/^checked 2 hr ago · since 17:30 ?stale$/)
    expect(provenance(w, 'Battery')).toBe('')
  })

  it('leaves out of the tiles the time the car fell asleep', async () => {
    const sleep = {
      value: 'asleep',
      reported_at: null,
      fetched_at: '2026-09-28T17:30:00Z',
      checked_at: '2026-09-28T19:03:00Z',
    }
    const w = await mounted({ ...state, sleep })
    expect(provenance(w, 'Vehicle')).toBe('')
    expect(provenance(w, 'Battery')).toBe('since 19:03')
  })

  it.each<[Locale, string, string]>([
    ['en', 'Unknown', 'Nothing read yet'],
    ['fr', 'Inconnu', "Rien n'a encore été relevé"],
    ['it', 'Sconosciuto', 'Ancora nessuna lettura'],
    ['nl', 'Onbekend', 'Nog niets uitgelezen'],
    ['sv', 'Okänt', 'Inget har lästs ännu'],
  ])('shows what was never read as unknown, in %s', async (locale, unknownText, never) => {
    i18n.global.locale.value = locale
    const w = await mounted(unknown)
    const values = w.findAll('.reading .value').map((v) => v.text())
    // The battery's three, the odometer, the position, and the charge's line: its cable, type and
    // target (no bar to show it).
    expect(values).toHaveLength(8)
    expect(new Set(values)).toEqual(new Set([unknownText]))
    // A status unknown says nothing worth a pill.
    expect(w.find('.charging-status').exists()).toBe(false)
    expect(w.text()).toContain(never)
    expect(w.findAll('time')).toHaveLength(0)
    expect(w.find('a[target="_blank"]').exists()).toBe(false)
  })

  it.each<[Locale, string, string]>([
    ['en', 'Battery capacity', 'Usable, from the variant'],
    ['fr', 'Capacité de la batterie', 'Utile, selon la variante'],
    ['it', 'Capacità della batteria', 'Utile, secondo la versione'],
    ['nl', 'Batterijcapaciteit', 'Bruikbaar, volgens de uitvoering'],
    ['sv', 'Batterikapacitet', 'Användbar, enligt varianten'],
  ])(
    'falls back on the variant where the car reports no capacity, in %s',
    async (locale, label, note) => {
      i18n.global.locale.value = locale
      fetchVehicle.mockResolvedValue(vehicle)
      const w = await mounted({ ...state, battery_capacity_kwh: null })
      expect(reading(w, label)).toEqual({ value: '64 kWh', details: note, stale: false })
    },
  )

  it('keeps the capacity the car reports over the variant', async () => {
    fetchVehicle.mockResolvedValue(vehicle)
    const w = await mounted(state)
    expect(reading(w, 'Battery capacity').value).toBe('78 kWh')
    expect(w.find('.variant-capacity').exists()).toBe(false)
  })

  // The way to connect again is the shell's, on every page of the vehicle.
  it('marks every value stale once the connection is lost', async () => {
    const lost = { ...state, connection: unknown.connection }
    const w = await mounted(lost)
    expect(w.findAll('.reading').every((r) => r.classes().includes('stale'))).toBe(true)
    expect(w.find('.v-alert').exists()).toBe(false)
  })

  it('shows an address on refresh without a map, then the saved place instead', async () => {
    fetchVehicleState.mockResolvedValue({ ...state, place: null })
    const { wrapper: w, queryClient } = mountWith(VehicleState, {
      props: { vehicle: state.vehicle_id },
    })
    await flushPromises()
    expect(w.find('.position-name').exists()).toBe(false)
    expect(reading(w, 'Last position').value).toBe('45.76400, 4.83570')
    const address = {
      address: 'Rue Nationale, Lille',
      address_source: {
        name: 'openstreetmap',
        attribution: '© OpenStreetMap contributors',
        url: null,
      },
    }
    fetchVehicleState.mockResolvedValue({ ...state, place: null, ...address })
    await queryClient.refetchQueries()
    await flushPromises()
    expect(w.get('.coordinates .position-name').text()).toBe(address.address)
    expect(w.get('.address-credits').text()).toContain(address.address_source.attribution)
    fetchVehicleState.mockResolvedValue({ ...state, ...address })
    await queryClient.refetchQueries()
    await flushPromises()
    expect(w.get('.coordinates .position-name').text()).toBe(state.place.name)
    expect(w.find('.address-credits').exists()).toBe(false)
    expect(reading(w, 'Last position').value).toBe('45.76400, 4.83570')
  })

  it('keeps the values when a refresh fails, and says so', async () => {
    fetchVehicleState.mockResolvedValue(state)
    const { wrapper: w, queryClient } = mountWith(VehicleState, {
      props: { vehicle: state.vehicle_id },
    })
    await flushPromises()
    fetchVehicleState.mockRejectedValue(new ApiError(502, 'unavailable', ''))
    await queryClient.refetchQueries()
    await flushPromises()
    expect(reading(w, 'State of charge').value).toBe('64%')
    expect(w.find('.v-alert').text()).toContain('The state could not be refreshed')
  })

  it('keeps its aside when the state cannot be loaded', async () => {
    fetchVehicleState.mockRejectedValue(new ApiError(502, 'unavailable', ''))
    const host = {
      render: () =>
        h(
          VehicleState,
          { vehicle: 'v1' },
          { aside: () => h('p', { class: 'aside' }, 'Last days') },
        ),
    }
    const { wrapper } = mountWith(host)
    await flushPromises()
    expect(wrapper.find('.v-alert').text()).toContain('The state could not be loaded.')
    expect(wrapper.find('.aside').text()).toBe('Last days')
  })

  it.each([
    [new ApiError(404, 'not_found', ''), 'This vehicle does not exist.'],
    [new ApiError(502, 'unavailable', ''), 'The state could not be loaded.'],
  ])('tells why there is no state: %s', async (e, message) => {
    fetchVehicleState.mockRejectedValue(e)
    const { wrapper } = mountWith(VehicleState, { props: { vehicle: 'nope' } })
    await flushPromises()
    expect(wrapper.find('.v-alert').text()).toContain(message)
  })

  // A <dl> holds only its dt/dd groups.
  it('titles its cards with headings, and keeps its lists of values valid', async () => {
    const w = await mounted(state)
    expect(w.findAll('.v-card-title').map((h) => h.element.tagName)).toEqual(['H2', 'H2'])
    // The battery is on the stage, not in a tile: its heading is for the outline.
    expect(w.find('.battery h2').text()).toBe('Battery')
    for (const dl of w.findAll('dl')) {
      for (const child of dl.element.children) {
        expect(child.tagName).toBe('DIV')
        expect([...child.children].map((c) => c.tagName)).toEqual(['DT', 'DD'])
      }
    }
    expect(w.find('[role="meter"]').attributes('aria-valuenow')).toBe('64')
  })

  it('says a car parked since its latest trip ended, not since its engine reading', async () => {
    const parked = {
      ...state,
      engine: { ...state.engine, value: 'stopped' },
      charging: { ...state.charging, status: { ...state.charging.status, value: 'done' } },
    }
    // No trip known: parked, without a time.
    let w = await mounted(parked)
    expect(plain(w.find('.headline-title .mode').text())).toBe('Parked')
    w.unmount()
    fetchTrips.mockResolvedValue({
      items: [
        {
          id: 't',
          start: { after: '2026-09-27T17:40:00Z', before: '2026-09-27T17:41:00Z' },
          end: { after: '2026-09-27T18:12:00Z', before: '2026-09-27T18:13:00Z' },
        },
      ],
      next_cursor: null,
    })
    w = await mounted(parked)
    expect(plain(w.find('.headline-title .mode').text())).toBe('Parked since 27 Sept 2026, 18:13')
    expect(w.find('[data-test="parked-since"]').attributes('datetime')).toBe('2026-09-27T18:13:00Z')
    w.unmount()
    // Charging, the latest trip says nothing of the mode.
    w = await mounted(state)
    expect(w.find('[data-test="parked-since"]').exists()).toBe(false)
  })

  it('says a car asleep or out of reach is left alone, since when, nothing when awake', async () => {
    const at = {
      reported_at: null,
      fetched_at: '2026-09-28T18:40:00Z',
      checked_at: '2026-09-28T19:06:00Z',
    }
    let w = await mounted({ ...state, sleep: { ...at, value: 'awake' } })
    expect(w.find('.sleep').exists()).toBe(false)
    w.unmount()
    w = await mounted({ ...state, sleep: { ...at, value: 'asleep' } })
    // Beside the mode, in the headline, which it tints; why the values are old, under it.
    expect(plain(w.find('.headline-title').text())).toBe('Charging · Asleep since 18:40')
    expect(w.find('.headline').classes()).toContain('asleep')
    expect(plain(w.find('.sleep-note').text())).toBe(
      'Runsten lets it sleep: what it measures is read when it wakes up.',
    )
    expect(w.find('.sleep').attributes('role')).toBe('status')
    w.unmount()
    // Its mode unknown: the sleep alone.
    w = await mounted({
      ...state,
      engine: null,
      charging: { ...state.charging, status: null, power_w: null },
      sleep: { ...at, value: 'asleep' },
    })
    expect(plain(w.find('.headline-title').text())).toBe('Asleep since 18:40')
    expect(w.find('.sleep time').attributes('datetime')).toBe(at.fetched_at)
    w.unmount()
    w = await mounted({ ...state, sleep: { ...at, value: 'offline' } })
    // Out of reach may be awake without a network: not said to sleep.
    expect(plain(w.find('.sleep').text())).toBe('· Out of reach since 18:40')
    expect(w.find('.headline').classes()).toContain('offline')
    expect(plain(w.find('.sleep-note').text())).toBe(
      'Runsten reads it again as soon as Tesla can reach it.',
    )
    // A car that tells nothing of its sleep (a Volvo): nothing either.
    w.unmount()
    w = await mounted(state)
    expect(w.find('.sleep').exists()).toBe(false)
  })

  it('tells the software and the update waiting for it, nothing for a car without', async () => {
    const at = {
      reported_at: null,
      fetched_at: '2026-09-28T18:40:00Z',
      checked_at: '2026-09-28T19:06:00Z',
    }
    const update = {
      status: 'downloading' as const,
      version: '2026.38.3.2',
      download_pct: 40,
      install_pct: null,
      duration_s: 2700,
      scheduled_at: null,
    }
    let w = await mounted({
      ...state,
      software: { ...at, value: '2026.38.3.1' },
      software_update: { ...at, value: update },
    })
    expect(reading(w, 'Software').value).toBe('2026.38.3.1')
    expect(reading(w, 'Software update').value).toBe('2026.38.3.2: Downloading, 40%')
    // Waiting for Wi-Fi: no progress to tell; without its version, the status alone.
    w.unmount()
    w = await mounted({
      ...state,
      software: { ...at, value: '2026.38.3.1' },
      software_update: { ...at, value: { ...update, status: 'waiting_wifi', version: null } },
    })
    expect(reading(w, 'Software update').value).toBe('Waiting for Wi-Fi')
    // Scheduled: when, as the owner set it.
    w.unmount()
    w = await mounted({
      ...state,
      software: { ...at, value: '2026.38.3.1' },
      software_update: {
        ...at,
        value: { ...update, status: 'scheduled', scheduled_at: '2026-09-29T01:50:00Z' },
      },
    })
    expect(reading(w, 'Software update').value).toBe(
      '2026.38.3.2: Scheduled for 29 Sept 2026, 01:50',
    )
    w.unmount()
    w = await mounted(state)
    expect(() => reading(w, 'Software')).toThrow()
    expect(() => reading(w, 'Software update')).toThrow()
  })

  it('says in a tile whether the car is locked and what is open, nothing for a car without', async () => {
    const at = {
      reported_at: '2026-09-28T19:00:00Z',
      fetched_at: '2026-09-28T19:00:30Z',
      checked_at: '2026-09-28T19:05:00Z',
    }
    const closed = {
      front_left: 'closed',
      front_right: 'closed',
      rear_left: 'closed',
      rear_right: 'closed',
    } as const
    const doors = {
      ...closed,
      locked: true,
      hood: 'closed',
      tailgate: 'closed',
      tank_lid: null,
      sentry: null,
      alarm_triggered: null,
    } as const
    const windows = { ...closed, sunroof: null } as const
    // Each part of the line: the pill and the facts.
    const line = (w: Awaited<ReturnType<typeof mounted>>) =>
      w
        .findAll('[data-test="openings"] .row > *')
        .map((e) => plain(e.text()))
        .join(' | ')
    let w = await mounted({
      ...state,
      doors: { ...at, value: doors },
      windows: { ...at, value: windows },
    })
    expect(line(w)).toBe('Locked | All closed')
    expect(w.find('[data-test="openings"] h2').text()).toBe('Doors and windows')
    expect(plain(w.find('[data-test="openings"] .details').text())).toBe('since 19:00')
    expect(w.find('[data-test="openings"] .measured').exists()).toBe(false)
    w.unmount()
    // Unlocked, watching, a window open and a door ajar; measured hours before: said.
    w = await mounted({
      ...state,
      doors: {
        ...at,
        reported_at: '2026-09-28T15:00:00Z',
        value: { ...doors, locked: false, rear_left: 'ajar', sentry: true },
      },
      windows: { ...at, value: { ...windows, front_left: 'open', rear_right: 'open' } },
    })
    expect(line(w)).toBe(
      'Unlocked | Open: front left window and rear right window | Ajar: rear left door',
    )
    // Sentry Mode watching, in the tile's title, as each tile says what of it runs.
    expect(plain(w.find('[data-test="openings"] h2 .sentry').text())).toBe('Sentry Mode on')
    expect(w.find('[data-test="openings"] .measured').text()).toBe('The car last measured 15:00')
    w.unmount()
    // The alarm going off, in a red pill of the title; idle, nothing said.
    w = await mounted({
      ...state,
      doors: { ...at, value: { ...doors, alarm_triggered: true } },
      windows: { ...at, value: windows },
    })
    expect(plain(w.find('[data-test="openings"] h2 .alarm').text())).toBe('Alarm triggered')
    expect(w.find('[data-test="openings"] h2 .status-pill--error').exists()).toBe(true)
    w.unmount()
    w = await mounted({
      ...state,
      doors: { ...at, value: { ...doors, alarm_triggered: false } },
      windows: { ...at, value: windows },
    })
    expect(w.find('[data-test="openings"] h2 .alarm').exists()).toBe(false)
    w.unmount()
    // The windows alone, the lock untold: no pill, and closed said of the windows only.
    w = await mounted({ ...state, windows: { ...at, value: windows } })
    expect(line(w)).toBe('Windows closed')
    w.unmount()
    // The doors alone: closed said of the doors only.
    w = await mounted({ ...state, doors: { ...at, value: doors } })
    expect(line(w)).toBe('Locked | Doors closed')
    w.unmount()
    // Read apart and the windows checked longer ago: the line takes their times, and the
    // older of the car's measures.
    w = await mounted({
      ...state,
      doors: { ...at, value: doors },
      windows: {
        reported_at: '2026-09-28T14:00:00Z',
        fetched_at: '2026-09-28T16:00:00Z',
        checked_at: '2026-09-28T18:00:00Z',
        value: windows,
      },
    })
    expect(plain(w.find('[data-test="openings"] .details').text())).toBe('since 16:00')
    expect(w.find('[data-test="openings"] .measured').text()).toBe('The car last measured 14:00')
    w.unmount()
    w = await mounted(state)
    expect(w.find('[data-test="openings"]').exists()).toBe(false)
  })

  it('tells the temperatures and the climate that runs, nothing for a car without', async () => {
    const at = {
      reported_at: null,
      fetched_at: '2026-09-28T18:40:00Z',
      checked_at: '2026-09-28T19:06:00Z',
    }
    const climate = {
      outside_temp_c: { ...at, value: -3.5 },
      cabin_temp_c: { ...at, value: 19.5 },
      on: { ...at, value: true },
      preconditioning: { ...at, value: false },
      battery_heater: { ...at, value: true },
      setpoint_c: null,
    }
    let w = await mounted({ ...state, climate })
    expect(reading(w, 'Outside').value).toBe('-3.5°C')
    expect(reading(w, 'Cabin').value).toBe('19.5°C')
    // Without a setpoint, that it runs, without a way.
    expect(w.find('.climate-running').text()).toBe('Climate on')
    expect(w.find('[data-test=activity-climate]').text()).toBe('Climate on')
    expect(w.find('.heater').text()).toBe('Battery heating')
    // With one, which way it goes: half a degree apart or more, it heats or cools.
    for (const [setpoint, text] of [
      [21, 'Heating to 21°C'],
      [18, 'Cooling to 18°C'],
      [19.5, 'Climate at 19.5°C'],
      [19.9, 'Climate at 19.9°C'],
    ] as const) {
      w.unmount()
      w = await mounted({
        ...state,
        climate: { ...climate, setpoint_c: { ...at, value: setpoint } },
      })
      expect(w.find('[data-test=activity-climate]').text()).toBe(text)
      expect(w.find('.climate-running').text()).toBe(text)
    }
    // Without the cabin's temperature, no way: the setpoint alone, the climate's setting.
    w.unmount()
    w = await mounted({
      ...state,
      climate: { ...climate, cabin_temp_c: null, setpoint_c: { ...at, value: 22 } },
    })
    expect(w.find('[data-test=activity-climate]').text()).toBe('Climate at 22°C')
    // Preconditioning says it, which runs the climate too; the heater off says nothing.
    w.unmount()
    w = await mounted({
      ...state,
      climate: {
        ...climate,
        preconditioning: { ...at, value: true },
        battery_heater: { ...at, value: false },
      },
    })
    expect(w.find('.climate-running').text()).toBe('Preconditioning')
    expect(w.find('.heater').exists()).toBe(false)
    w.unmount()
    w = await mounted({
      ...state,
      climate: {
        ...climate,
        on: { ...at, value: false },
        preconditioning: { ...at, value: true },
        setpoint_c: { ...at, value: 22 },
      },
    })
    expect(w.find('[data-test=activity-climate]').text()).toBe('Preconditioning to 22°C')
    // A setpoint with the climate off says nothing.
    w.unmount()
    w = await mounted({
      ...state,
      climate: { ...climate, on: { ...at, value: false }, setpoint_c: { ...at, value: 22 } },
    })
    expect(w.find('[data-test=activity-climate]').exists()).toBe(false)
    expect(w.find('.climate-running').exists()).toBe(false)
    // Without the cabin's temperature, nor a state of charge: what runs still says itself,
    // in the title of the vehicle, and over the battery on the stage.
    w.unmount()
    w = await mounted({
      ...state,
      soc_pct: null,
      climate: { ...climate, cabin_temp_c: null },
    })
    expect(() => reading(w, 'Cabin')).toThrow()
    expect(plain(w.find('h2 .climate-running').text())).toBe('Climate on')
    expect(plain(w.find('.battery .heater').text())).toBe('Battery heating')
    // A car without: neither the temperatures nor an Unknown in their place.
    w.unmount()
    w = await mounted(state)
    expect(() => reading(w, 'Outside')).toThrow()
    expect(() => reading(w, 'Cabin')).toThrow()
    expect(w.find('.climate-running').exists()).toBe(false)
    expect(w.find('[data-test=activity-climate]').exists()).toBe(false)
    expect(w.find('.heater').exists()).toBe(false)
  })

  it('says in the headline what runs: the charge, the climate, the heater, Sentry', async () => {
    const at = state.charging.power_w
    const pills = (w: Awaited<ReturnType<typeof mounted>>) =>
      w.findAll('[data-test="headline"] .activity').map((e) => plain(e.text()))
    let w = await mounted(state)
    expect(pills(w)).toEqual(['7.4 kW'])
    w.unmount()
    w = await mounted({
      ...state,
      charging: { ...state.charging, status: { ...at, value: 'discharging' } },
      climate: {
        ...state.climate,
        on: { ...at, value: true },
        battery_heater: { ...at, value: true },
      },
      doors: { ...at, value: { locked: true, sentry: true } },
    })
    expect(pills(w)).toEqual([
      'Discharging · 7.4 kW',
      'Climate on',
      'Battery heating',
      'Sentry Mode on',
    ])
    w.unmount()
    // Nothing running, no pill.
    w = await mounted({
      ...state,
      charging: { ...state.charging, status: { ...at, value: 'idle' }, power_w: null },
    })
    expect(pills(w)).toEqual([])
  })

  it('shows the tyres with the doors and windows, laid out as the wheels', async () => {
    const at = state.charging.power_w
    const doors = {
      front_left: 'closed',
      front_right: 'closed',
      rear_left: 'closed',
      rear_right: 'closed',
      locked: true,
      hood: 'closed',
      tailgate: 'closed',
      tank_lid: null,
      sentry: null,
      alarm_triggered: null,
    }
    const wheels = (w: Awaited<ReturnType<typeof mounted>>) =>
      w.findAll('[data-test="state-tyres"] .wheel').map((e) =>
        e
          .findAll('dt, .pressure, .warning')
          .map((d) => plain(d.text()))
          .join(' '),
      )
    fetchHealth.mockResolvedValue(health)
    let w = await mounted({ ...state, doors: { ...at, value: doors } })
    const tile = w.find('[data-test="openings"]')
    expect(plain(tile.find('h2').text())).toBe('Doors, windows and tyres')
    // Pressures in bar, a warning beside the one that is not OK; one rear tyre low.
    expect(wheels(w)).toEqual([
      'Front left 2.82 bar',
      'Front right 2.8 bar',
      'Rear left 2.48 bar Low',
      'Rear right Unknown Fault',
    ])
    expect(plain(tile.find('.tyres-head .status-pill').text())).toBe('Needs attention')
    // A tyre that warns in its tone's color.
    expect(w.findAll('[data-test="state-tyres"] .wheel')[2]?.classes()).toContain('text-warning')
    w.unmount()
    // A car that gives a warning per tyre, no pressure (a Volvo): the warnings, all OK.
    fetchHealth.mockResolvedValue({
      ...health,
      tyres: {
        ...health.tyres,
        wheels: health.tyres.wheels.map((t) => ({ ...t, pressure_kpa: null, warning: 'ok' })),
      },
    })
    w = await mounted(state)
    // Its tyres alone, without doors: the tile is theirs.
    expect(plain(w.find('[data-test="openings"] h2').text())).toBe('Tyres')
    expect(wheels(w)).toEqual(['Front left OK', 'Front right OK', 'Rear left OK', 'Rear right OK'])
    // Fine: nothing said of them, no pill.
    expect(w.find('.tyres-head .status-pill').exists()).toBe(false)
    w.unmount()
    // No tyres: no part, the tile the doors' alone.
    fetchHealth.mockResolvedValue({ ...health, tyres: null })
    w = await mounted({ ...state, doors: { ...at, value: doors } })
    expect(plain(w.find('[data-test="openings"] h2').text())).toBe('Doors and windows')
    expect(w.find('[data-test="state-tyres"]').exists()).toBe(false)
  })

  it("tells the car's latest measure once it is older than half an hour", async () => {
    let w = await mounted(state)
    expect(w.find('.reported').exists()).toBe(false)
    w.unmount()
    vi.setSystemTime(Date.parse('2026-09-28T19:32:01Z'))
    w = await mounted(state)
    // The latest of the car's own times: the battery's, though the odometer's is older.
    expect(w.find('.reported').text()).toBe('The car last measured 19:02')
    expect(w.find('.reported').attributes('datetime')).toBe('2026-09-28T19:02:00Z')
  })

  it('says a car charging or driving has told nothing for an hour, not a parked one', async () => {
    vi.setSystemTime(Date.parse('2026-09-28T20:02:01Z'))
    // Charging, its latest measure over an hour old: said in its place.
    let w = await mounted(state)
    expect(w.find('[data-test="silent"]').text()).toBe(
      'Nothing from the car since 19:02: it may have stopped, or lost its connection',
    )
    expect(w.find('.reported').exists()).toBe(false)
    w.unmount()
    // Driving: the same.
    const stopped = { ...state.charging.status, value: 'idle' }
    const running = { ...state.engine, value: 'running' }
    w = await mounted({
      ...state,
      engine: running,
      charging: { ...state.charging, status: stopped },
    })
    expect(w.find('[data-test="silent"]').exists()).toBe(true)
    w.unmount()
    // Parked: a car may stay silent for days, its latest measure said only.
    w = await mounted({ ...state, charging: { ...state.charging, status: stopped } })
    expect(w.find('[data-test="silent"]').exists()).toBe(false)
    expect(w.find('.reported').text()).toBe('The car last measured 19:02')
    w.unmount()
    // A charge's time left measured within the hour: the car still tells, nothing said.
    const fresh = '2026-09-28T19:30:00Z'
    w = await mounted({
      ...state,
      charging: {
        ...state.charging,
        time_left: {
          value: { duration_s: 3600, to: 'full' },
          reported_at: fresh,
          fetched_at: fresh,
          checked_at: fresh,
        },
      },
    })
    expect(w.find('[data-test="silent"]').exists()).toBe(false)
    expect(w.find('.reported').text()).toBe('The car last measured 19:30')
    w.unmount()
    // Its cabin's temperature measured within the hour: the same.
    w = await mounted({
      ...state,
      climate: {
        ...state.climate,
        cabin_temp_c: { value: 18, reported_at: fresh, fetched_at: fresh, checked_at: fresh },
      },
    })
    expect(w.find('[data-test="silent"]').exists()).toBe(false)
    w.unmount()
    // Within the hour: its latest measure only.
    vi.setSystemTime(Date.parse('2026-09-28T20:01:59Z'))
    w = await mounted(state)
    expect(w.find('[data-test="silent"]').exists()).toBe(false)
    expect(w.find('.reported').exists()).toBe(true)
  })

  it("tries the next vehicle's picture after one failed", async () => {
    fetchVehicle.mockResolvedValue(vehicles.items[0])
    fetchVehicleState.mockResolvedValue(state)
    // The page keeps the widget when another vehicle is chosen in the bar.
    const props = reactive({ vehicle: state.vehicle_id })
    const { wrapper: w } = mountWith(VehicleState, { props })
    await flushPromises()
    w.findComponent({ name: 'VehiclePicture' }).vm.$emit('unavailable')
    await flushPromises()
    expect(w.findComponent({ name: 'VehiclePicture' }).exists()).toBe(false)
    props.vehicle = 'another-vehicle'
    await flushPromises()
    expect(w.findComponent({ name: 'VehiclePicture' }).exists()).toBe(true)
  })

  it('fills the battery bar of the stage once as it is shown', async () => {
    const w = await mounted(state)
    expect(w.find('.soc .fill').classes()).toContain('entering')
  })

  it("shows a plug-in hybrid's fuel level and range after the battery", async () => {
    const w = await mounted(fuel)
    const section = w.find('[data-test="fuel"]')
    expect(section.find('h2').text()).toBe('Fuel')
    expect(reading(w, 'Fuel level').value).toBe('41.5 l')
    expect(reading(w, 'Range on fuel').value).toBe('520 km')
    expect(w.find('[data-test="battery"] + [data-test="fuel"]').exists()).toBe(true)
  })

  it('shows the fuel section with its range alone', async () => {
    const w = await mounted({ ...fuel, fuel_l: null })
    expect(reading(w, 'Fuel level').value).toBe('Unknown')
    expect(reading(w, 'Range on fuel').value).toBe('520 km')
  })

  it('says nothing of fuel for an electric car', async () => {
    const w = await mounted(state)
    expect(w.find('[data-test="fuel"]').exists()).toBe(false)
    expect(plain(w.text())).not.toContain('Fuel')
  })
})
