import { flushPromises, type DOMWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { h, reactive } from 'vue'
import type { ConnectionSettings } from '@/entities/connection'
import type { Vehicle } from '@/entities/vehicle'
import { ConnectionPage } from '@/pages/connection'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import vehicles from '@fixtures/vehicles.json'
import { mountWith, testRouter } from '@test/utils'

// The page that lifts the limits: none in the public build, one in a test.
const extension = vi.hoisted(() => ({ limitsPage: null as string | null }))
vi.mock('@/entities/session/extensions', () => ({
  get limitsPage() {
    return extension.limitsPage
  },
}))

// The flags, as the session gives them: source.tesla on, source.polestar-id, source.bmw,
// source.pleos, source.skoda, source.renault, source.ford and source.demo off (BMW's, Pleos's and Škoda's are on in
// the app, but the other tests have three tabs), unless a test turns them over.
const flag = vi.hoisted(() => ({
  tesla: true,
  polestarId: false,
  bmw: false,
  pleos: false,
  skoda: false,
  renault: false,
  ford: false,
  demo: false,
}))
// Read through reactive(flag), the proxy Vue keeps for it: a test that turns a source over
// on a mounted page does it through reactive(flag) too.
vi.mock('@/features/view-flags', async () => {
  const { computed, reactive } = await import('vue')
  const flags = reactive(flag)
  return {
    useFlag: (name: string) =>
      computed(() =>
        name === 'source.polestar-id'
          ? flags.polestarId
          : name === 'source.bmw'
            ? flags.bmw
            : name === 'source.pleos'
              ? flags.pleos
              : name === 'source.skoda'
                ? flags.skoda
                : name === 'source.renault'
                  ? flags.renault
                  : name === 'source.ford'
                    ? flags.ford
                    : name === 'source.demo'
                      ? flags.demo
                      : flags.tesla,
      ),
  }
})

// The brands' sections an extension sets: none in the public build, one in a test.
const brands = vi.hoisted(() => ({ sections: {} as Record<string, unknown> }))
vi.mock('@/pages/connection/extensions', () => ({
  get extensionBrandSections() {
    return brands.sections
  },
}))

const mocks = vi.hoisted(() => ({
  fetchVehicles: vi.fn(),
  fetchConnection: vi.fn(),
  deleteDemo: vi.fn(),
  deletePleosCredential: vi.fn(),
  deleteSkodaCredential: vi.fn(),
  deleteRenault: vi.fn(),
  deleteFord: vi.fn(),
}))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  fetchVehicles: mocks.fetchVehicles,
}))
vi.mock('@/entities/connection', async (original) => ({
  ...(await original<typeof import('@/entities/connection')>()),
  fetchConnection: mocks.fetchConnection,
  deleteDemo: mocks.deleteDemo,
  deletePleosCredential: mocks.deletePleosCredential,
  deleteSkodaCredential: mocks.deleteSkodaCredential,
  deleteRenault: mocks.deleteRenault,
  deleteFord: mocks.deleteFord,
}))

// Self-hosting: the instance's key reads the vehicles.
const selfHosted: ConnectionSettings = {
  volvo: true,
  connected: true,
  client_id: 'runsten-dev',
  instance_key: { last4: 'e123' },
  api_key: null,
  polestar: null,
  tesla: null,
  polestar_id: null,
  bmw: null,
  pleos: null,
  skoda: null,
  renault: null,
  ford: null,
  ford_application: { redirect_uri: 'http://localhost/auth/ford/callback', callback: false },
  demo: null,
}
// The hosted offer: no instance key, the account gives its own.
const hosted: ConnectionSettings = {
  volvo: true,
  connected: false,
  client_id: 'runsten-dev',
  instance_key: null,
  api_key: null,
  polestar: null,
  tesla: null,
  polestar_id: null,
  bmw: null,
  pleos: null,
  skoda: null,
  renault: null,
  ford: null,
  ford_application: { redirect_uri: 'http://localhost/auth/ford/callback', callback: false },
  demo: null,
}

const items = vehicles.items as Vehicle[]
const plain = (s: string) => s.replace(/\s+/g, ' ').trim()

beforeEach(() => {
  flag.tesla = true
  flag.polestarId = false
  flag.bmw = false
  flag.pleos = false
  flag.skoda = false
  flag.renault = false
  flag.ford = false
  flag.demo = false
  mocks.fetchVehicles.mockReset()
  mocks.fetchVehicles.mockResolvedValue(items)
  mocks.fetchConnection.mockReset()
  mocks.fetchConnection.mockResolvedValue(selfHosted)
  mocks.deleteDemo.mockReset()
  mocks.deletePleosCredential.mockReset()
  mocks.deleteSkodaCredential.mockReset()
  mocks.deleteRenault.mockReset()
  mocks.deleteFord.mockReset()
  vi.useFakeTimers({ now: Date.parse('2026-09-28T07:05:00Z'), toFake: ['Date'] })
})
afterEach(() => {
  extension.limitsPage = null
  brands.sections = {}
  vi.useRealTimers()
})

async function page(props: { vehicle?: string } = {}) {
  const { wrapper } = mountWith(ConnectionPage, { props })
  await flushPromises()
  return wrapper
}

// pageAt opens the page at a URL, as a sign-in comes back to it.
async function pageAt(url: string) {
  const router = testRouter()
  await router.push(url)
  const { wrapper } = mountWith(ConnectionPage, { router })
  await flushPromises()
  return { w: wrapper, router }
}

// facts reads a <dl> as its labels and values.
function facts(dl: DOMWrapper<Element>) {
  return Object.fromEntries(
    dl.findAll('.fact').map((f) => [f.find('dt').text(), plain(f.find('dd').text())]),
  )
}

describe('ConnectionPage', () => {
  it('has one tab per brand, each with its connection and its vehicles', async () => {
    const w = await page()
    expect(w.find('h1').text()).toBe('Connection')
    // A dot on each tab whose vehicles need the user: a lost grant, a Polestar unshared.
    expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toEqual([
      'Volvo needs your attention',
      'Polestar needs your attention',
      'Tesla',
    ])
    expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('Volvo')
    // Self-hosting: the instance's key reads every vehicle, there is none to give.
    expect(w.findAll('h2').map((h) => h.text())).toEqual([
      'Volvo ID',
      'Volvo application',
      'Vehicles',
    ])
    expect(w.find('.api-key-form').exists()).toBe(false)
    expect(w.findAll('.vehicle-collection h3').map((h) => h.text())).toEqual([
      'XC40 Recharge Twin · 2021',
      'YV1SMLT0000DT0002',
      'EX30 Single Motor Extended Range · 2024',
      'YV1SMLT0000DT0005',
    ])

    await w.findAll('[role="tab"]')[1]?.trigger('click')
    await flushPromises()
    // The Volvo panel, once shown, stays in the page, hidden.
    const panel = w.find('#connection-panel-polestar')
    expect(panel.findAll('h2').map((h) => h.text())).toEqual(['Polestar Data Portal', 'Vehicles'])
    expect(panel.findAll('.vehicle-collection h3').map((h) => h.text())).toEqual([
      'Polestar 2 Long Range Dual Motor / Performance · 2024',
    ])

    // Tesla's, without a vehicle yet: the form to give a refresh token.
    await w.findAll('[role="tab"]')[2]?.trigger('click')
    await flushPromises()
    const tesla = w.find('#connection-panel-tesla')
    expect(tesla.findAll('h2').map((h) => h.text())).toEqual(['Tesla account'])
    expect(tesla.find('#tesla-refresh-token').exists()).toBe(true)
  })

  it('leaves Volvo out on an instance without its application', async () => {
    mocks.fetchConnection.mockResolvedValue({
      ...selfHosted,
      volvo: false,
      client_id: '',
      instance_key: null,
    })
    mocks.fetchVehicles.mockResolvedValue(items.filter((v) => v.connection.provider === 'polestar'))
    const w = await page()
    expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toEqual([
      'Polestar needs your attention',
      'Tesla',
    ])
    expect(w.find('#connection-panel-polestar').exists()).toBe(true)
    expect(w.find('a[href="auth/volvo/start"]').exists()).toBe(false)
  })

  it('tells why the Volvos from before are not read, without the application', async () => {
    mocks.fetchConnection.mockResolvedValue({
      ...selfHosted,
      volvo: false,
      client_id: '',
      instance_key: null,
    })
    const w = await page()
    expect(w.findAll('[role="tab"]')).toHaveLength(3)
    const panel = w.find('#connection-panel-volvo')
    expect(panel.findAll('h2').map((h) => h.text())).toEqual(['Volvo not configured', 'Vehicles'])
    expect(panel.text()).toContain('This instance has no Volvo application')
    expect(w.find('a[href="auth/volvo/start"]').exists()).toBe(false)
    expect(w.find('.api-key-form').exists()).toBe(false)
  })

  it('offers the Polestar ID in the Polestar tab while its flag is on', async () => {
    flag.polestarId = true
    const router = testRouter()
    await router.push('/connection#polestar')
    const { wrapper } = mountWith(ConnectionPage, { router })
    await flushPromises()
    const panel = wrapper.find('#connection-panel-polestar')
    expect(panel.findAll('h2').map((h) => h.text())).toEqual([
      'Polestar Data Portal',
      'Polestar ID Beta',
      'Vehicles',
    ])
    expect(panel.find('.polestar-id-form').exists()).toBe(true)
  })

  it('reads a Polestar of the Polestar ID in the Polestar tab, and tells it off', async () => {
    const polestar = items.find((v) => v.connection.provider === 'polestar')
    if (!polestar) throw new Error('fixture')
    mocks.fetchVehicles.mockResolvedValue([
      {
        ...polestar,
        id: 'polestar-id-1',
        connection: { ...polestar.connection, provider: 'polestar_id', credential: 'refused' },
      },
    ])
    const w = await page({ vehicle: 'polestar-id-1' })
    expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('Polestar')
    const panel = w.find('#connection-panel-polestar')
    expect(panel.find('.polestar-id-off').text()).toContain(
      'The Polestar ID is not offered on this instance',
    )
    expect(panel.find('.polestar-id-form').exists()).toBe(false)
    const v = panel.find('.vehicle-collection')
    expect(v.find('.state').text()).toBe('Not read: the Polestar ID refused the sign-in')
    expect(facts(v.find('dl'))).toMatchObject({
      'Next reading': 'None until the Polestar ID is connected again',
    })
  })

  it('leaves the Tesla tab out while its flag is off', async () => {
    flag.tesla = false
    const w = await page()
    expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toEqual([
      'Volvo needs your attention',
      'Polestar needs your attention',
    ])
    expect(w.find('#connection-panel-tesla').exists()).toBe(false)
  })

  it('tells why Teslas from before are not read while its flag is off', async () => {
    flag.tesla = false
    const [car] = items
    if (!car) throw new Error('fixture')
    mocks.fetchVehicles.mockResolvedValue([
      {
        ...car,
        id: 'tesla-1',
        connection: { ...car.connection, provider: 'tesla', credential: 'set' },
      },
    ])
    const w = await page()
    expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('Tesla')
    const panel = w.find('#connection-panel-tesla')
    expect(panel.find('.tesla-off').text()).toContain(
      "Tesla's Owner API is not offered on this instance",
    )
    expect(panel.find('#tesla-refresh-token').exists()).toBe(false)
  })

  it("reads a Tesla of the Fleet API in the Tesla tab, and tells its sign-in's removal", async () => {
    flag.tesla = false
    const car = items.find((v) => v.connection.provider === 'polestar')
    if (!car) throw new Error('fixture')
    mocks.fetchVehicles.mockResolvedValue([
      {
        ...car,
        id: 'tesla-fleet-1',
        connection: { ...car.connection, provider: 'tesla_fleet', credential: 'missing' },
      },
    ])
    const w = await page({ vehicle: 'tesla-fleet-1' })
    expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('Tesla')
    const v = w.find('#connection-panel-tesla .vehicle-collection')
    expect(w.find('#connection-panel-tesla .tesla-off').exists()).toBe(false)
    expect(v.find('.state').text()).toBe('Not read: not signed in with Tesla')
    expect(facts(v.find('dl'))).toMatchObject({
      'Next reading': 'None until the owner signs in with Tesla again',
    })
  })

  it('tells a Tesla no longer in its account as such', async () => {
    const polestar = items.find((v) => v.connection.provider === 'polestar')
    if (!polestar) throw new Error('fixture')
    mocks.fetchVehicles.mockResolvedValue([
      { ...polestar, connection: { ...polestar.connection, provider: 'tesla' } },
    ])
    const w = await page()
    const v = w.find('#connection-panel-tesla .vehicle-collection')
    expect(v.find('.state').text()).toBe('Not read: the vehicle is no longer in the Tesla account')
    expect(facts(v.find('dl'))).toMatchObject({
      'Next reading': 'None: the vehicle is no longer in the Tesla account',
    })
  })

  it('puts no dot on a tab whose vehicles are read', async () => {
    const [car] = items
    if (!car) throw new Error('fixture')
    mocks.fetchVehicles.mockResolvedValue([
      { ...car, collection: { ...car.collection, quota: [] } },
    ])
    const w = await page()
    expect(w.findAll('[role="tab"] .attention')).toHaveLength(0)
  })

  // The vehicles still read: the credential alone needs the user.
  it("puts a dot on Polestar's tab when its credential is to be renewed", async () => {
    const [car] = items
    if (!car) throw new Error('fixture')
    mocks.fetchVehicles.mockResolvedValue([
      { ...car, collection: { ...car.collection, quota: [] } },
    ])
    mocks.fetchConnection.mockResolvedValue({
      ...selfHosted,
      polestar: {
        last4: '0123',
        set_at: '2026-07-01T07:00:00Z',
        expires_at: '2026-09-29T07:00:00Z',
        refused_at: null,
      },
    })
    const w = await page()
    expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toEqual([
      'Volvo',
      'Polestar needs your attention',
      'Tesla',
    ])
  })

  it('tells the Volvo ID, and connects it again', async () => {
    const w = await page()
    const section = w.find('[aria-labelledby="connection-volvo-title"]')
    expect(facts(section.find('dl'))).toEqual({
      Status: 'Connected',
      Authorized: '05:00',
      'Authorization renewed': '06:00',
    })
    expect(section.find('a').attributes('href')).toBe('auth/volvo/start')
    expect(section.find('a').text()).toBe('Reconnect the Volvo ID')
    expect(section.text()).toContain('tick “Remember me”')
  })

  it("tells the instance's application, by its client ID and the end of its key", async () => {
    const w = await page()
    const section = w.find('[aria-labelledby="connection-app-title"]')
    expect(facts(section.find('dl'))).toEqual({
      'Client ID': 'runsten-dev',
      'Application key': 'Ending in e123',
    })
    expect(section.text()).toContain('the secret is never shown')
  })

  it('tells a lost grant, and when', async () => {
    mocks.fetchVehicles.mockResolvedValue([items[1]])
    const w = await page()
    const section = w.find('[aria-labelledby="connection-volvo-title"]')
    expect(facts(section.find('dl'))).toEqual({
      Status: 'Re-authentication required',
      Authorized: '05:00',
      Lost: '06:30',
      Reason: 'refresh token expired',
    })
    expect(section.find('a').classes()).toContain('bg-warning')
  })

  it('tells how each vehicle is read', async () => {
    // Read from the messages: an instance may word them otherwise.
    const passedAt = i18n.global.t('connection.facts.passedAt')
    const w = await page()
    const [car, lost, never] = w.findAll('.vehicle-collection')
    expect(car?.find('.state').text()).toBe(
      'Volvo quota reached until 09:00: battery and charging, position',
    )
    expect(car && facts(car.find('dl'))).toEqual({
      'Polling mode': 'Charging',
      [passedAt]: '5 min ago',
      'Latest successful reading': '06:59',
      'Next reading': 'At the next pass',
      'Quota reached': 'battery and charging until 08:00, position until 09:00',
      'Latest failure': 'Quota reached · 06:40location · HTTP 403',
    })
    expect(car?.find('.failure-where').text()).toBe('location · HTTP 403')
    expect(lost?.find('.state').text()).toBe('Not read: the Volvo ID must be connected again')
    expect(lost && facts(lost.find('dl'))).toMatchObject({
      'Next reading': 'None until the Volvo ID is connected again',
      'Latest failure': 'Volvo ID unreachable · 06:30',
    })
    expect(never?.find('.state').text()).toBe(i18n.global.t('connection.state.waiting'))
    expect(never && facts(never.find('dl'))).toEqual({
      'Polling mode': 'Unknown',
      [passedAt]: 'Never',
      'Latest successful reading': 'Unknown',
      'Next reading': 'Unknown',
      'Latest failure': 'None',
    })
  })

  it('tells how a Polestar is read, and takes its credential', async () => {
    const router = testRouter()
    await router.push('/connection#polestar')
    const { wrapper: w } = mountWith(ConnectionPage, { router })
    await flushPromises()
    const v = w.find('.vehicle-collection')
    expect(v?.find('.state').text()).toBe(
      'Not read: the vehicle is no longer shared with the credential',
    )
    expect(v && facts(v.find('dl'))).toMatchObject({
      'Next reading': 'None: the vehicle is no longer shared with the credential',
      'Latest failure': 'Vehicle no longer shared · 06:00battery · HTTP 403',
    })
    expect(w.find('[aria-labelledby="connection-polestar-title"] .polestar-form').exists()).toBe(
      true,
    )
    // Out of beta: its tab no longer says so.
    expect(w.find('#connection-tab-polestar .beta').exists()).toBe(false)
  })

  describe('opened at a tab', () => {
    const selected = (w: { find: (s: string) => DOMWrapper<Element> }) =>
      w.find('[role="tab"][aria-selected="true"]').attributes('id')

    it("opens the hash's tab", async () => {
      mocks.fetchConnection.mockResolvedValue(hosted)
      const router = testRouter()
      await router.push('/connection#polestar')
      const { wrapper } = mountWith(ConnectionPage, { router })
      await flushPromises()
      expect(selected(wrapper)).toBe('connection-tab-polestar')
      expect(wrapper.find('.polestar-form').exists()).toBe(true)
    })

    it('opens the tab of the vehicle it was opened from', async () => {
      const w = await page({ vehicle: '0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a06' })
      expect(selected(w)).toBe('connection-tab-polestar')
    })

    it('opens the tab of the only brand the account has', async () => {
      const polestar = items[4]
      if (!polestar) throw new Error('fixture')
      mocks.fetchVehicles.mockResolvedValue([polestar])
      const w = await page()
      expect(selected(w)).toBe('connection-tab-polestar')
    })

    it('keeps the tab chosen in the hash', async () => {
      const router = testRouter()
      await router.push('/connection?vehicle=v1')
      const { wrapper } = mountWith(ConnectionPage, { router })
      await flushPromises()
      expect(selected(wrapper)).toBe('connection-tab-volvo')
      await wrapper.find('#connection-tab-polestar').trigger('click')
      await vi.waitFor(() => expect(router.currentRoute.value.hash).toBe('#polestar'))
      expect(router.currentRoute.value.query).toEqual({ vehicle: 'v1' })
    })
  })

  it('takes the Volvo ID from a Volvo, whatever comes first', async () => {
    const [car, , , , polestar] = items
    if (!car || !polestar) throw new Error('fixture')
    mocks.fetchVehicles.mockResolvedValue([polestar, car])
    const w = await page()
    const section = w.find('[aria-labelledby="connection-volvo-title"]')
    expect(facts(section.find('dl'))).toMatchObject({ Status: 'Connected', Authorized: '05:00' })
  })

  it('shows a next reading still ahead as its time', async () => {
    vi.setSystemTime(Date.parse('2026-09-28T07:00:30Z'))
    const w = await page()
    const car = w.find('.vehicle-collection')
    expect(facts(car.find('dl'))['Next reading']).toBe('07:01')
  })

  it('offers to connect a Volvo ID without a vehicle', async () => {
    mocks.fetchVehicles.mockResolvedValue([])
    mocks.fetchConnection.mockResolvedValue({ ...selfHosted, connected: false })
    const w = await page()
    expect(w.text()).toContain('No Volvo ID connected yet: Runsten reads no Volvo.')
    expect(w.find('a[href="auth/volvo/start"]').text()).toBe('Connect a Volvo ID')
    expect(w.text()).toContain(
      'tick “Remember me”: without it, Volvo ends the connection after an hour',
    )
    expect(w.findAll('h2').map((h) => h.text())).toEqual(['Volvo ID', 'Volvo application'])
  })

  it('asks for the key before the Volvo ID, on an instance without its own', async () => {
    mocks.fetchVehicles.mockResolvedValue([])
    mocks.fetchConnection.mockResolvedValue(hosted)
    const w = await page()
    expect(w.findAll('h2').map((h) => h.text())).toEqual(['Volvo key', 'Volvo ID'])
    expect(w.find('.api-key-form form').exists()).toBe(true)
    expect(w.find('a[href="auth/volvo/start"]').exists()).toBe(false)
    expect(w.find('[aria-labelledby="connection-volvo-title"]').text()).toContain(
      'Give your Volvo key first, above',
    )
  })

  it('connects the Volvo ID once the key is given', async () => {
    mocks.fetchVehicles.mockResolvedValue([])
    mocks.fetchConnection.mockResolvedValue({
      ...hosted,
      api_key: { last4: 'cdef', set_at: '2026-09-28T05:00:00Z', refused_at: null },
    })
    const w = await page()
    expect(w.findAll('h2').map((h) => h.text())).toEqual(['Volvo key', 'Volvo ID'])
    expect(w.find('a[href="auth/volvo/start"]').text()).toBe('Connect a Volvo ID')
  })

  it('tells a key refused at the connection, the Volvo ID kept', async () => {
    mocks.fetchVehicles.mockResolvedValue([])
    mocks.fetchConnection.mockResolvedValue({
      volvo: true,
      connected: true,
      client_id: 'runsten-dev',
      instance_key: null,
      api_key: {
        last4: 'cdef',
        set_at: '2026-09-28T05:00:00Z',
        refused_at: '2026-09-28T05:01:00Z',
      },
    })
    const w = await page()
    expect(w.find('.refused .v-alert-title').text()).toBe('Your Volvo key was refused')
    expect(w.find('[aria-labelledby="connection-volvo-title"]').text()).toContain(
      'Your Volvo ID is connected, but no vehicle is listed yet',
    )
  })

  it('tells a Volvo ID without vehicle, its key accepted', async () => {
    mocks.fetchVehicles.mockResolvedValue([])
    mocks.fetchConnection.mockResolvedValue({
      ...hosted,
      volvo: true,
      connected: true,
      api_key: { last4: 'cdef', set_at: '2026-09-28T05:00:00Z', refused_at: null },
    })
    const w = await page()
    expect(w.find('.refused').exists()).toBe(false)
    const section = w.find('[aria-labelledby="connection-volvo-title"]').text()
    expect(section).toContain('Your Volvo ID is connected, but it has no vehicle')
    expect(section).not.toContain('refused')
    expect(section).toContain('click “Reconnect the Volvo ID”')
  })

  it('tells a vehicle whose key was refused', async () => {
    const [car] = items
    if (!car) throw new Error('fixture')
    mocks.fetchVehicles.mockResolvedValue([
      { ...car, connection: { ...car.connection, api_key: 'refused' } },
    ])
    const w = await page()
    const v = w.find('.vehicle-collection')
    expect(v.find('.state').text()).toBe('Not read: Volvo refused the application key')
  })

  it('tells a failure', async () => {
    mocks.fetchVehicles.mockRejectedValue(new ApiError(502, 'unavailable', ''))
    const w = await page()
    expect(w.find('.v-alert').text()).toContain('The connection could not be loaded.')
  })

  it('tells a failure to read the key', async () => {
    mocks.fetchConnection.mockRejectedValue(new ApiError(502, 'unavailable', ''))
    const w = await page()
    expect(w.find('.v-alert').text()).toContain('The connection could not be loaded.')
  })

  it('leads back to the vehicle it was opened from', async () => {
    const w = await page({ vehicle: 'v1' })
    expect(w.find('a.back').attributes('href')).toBe('/vehicles/v1')
  })

  it('tells the outcome of the Volvo ID flow it comes back from, once', async () => {
    const { w, router } = await pageAt('/connection?volvo=connected&vehicle=v1')
    expect(w.find('.v-alert').text()).toContain('Volvo ID connected')
    await vi.waitFor(() => expect(router.currentRoute.value.query).toEqual({ vehicle: 'v1' }))
  })

  it('warns when Volvo refused the key at the connection', async () => {
    const { w } = await pageAt('/connection?volvo=key_refused')
    expect(w.find('.v-alert').text()).toContain('Volvo refused your key')
  })

  it('warns when the Volvo ID was connected for an hour only, "Remember me" not ticked', async () => {
    const { w } = await pageAt('/connection?volvo=short_session')
    expect(w.find('.v-alert').text()).toContain('connected, but only for an hour')
    expect(w.find('.v-alert').text()).toContain('Click “Reconnect the Volvo ID” and tick it.')
  })

  it("ignores a short session from another brand's sign-in", async () => {
    const { w } = await pageAt('/connection?tesla=short_session')
    expect(w.find('.v-alert').exists()).toBe(false)
  })

  it('warns when the Volvo ID has no vehicle', async () => {
    const { w } = await pageAt('/connection?volvo=no_vehicle')
    expect(w.find('.v-alert').text()).toContain('Your Volvo ID has no vehicle')
    expect(w.find('.v-alert').text()).toContain('click “Reconnect the Volvo ID” again') // the button shown: a connection is in place
  })

  it.each([null, '/plans'])(
    'warns when the Volvo ID has too many vehicles, leading to the page that lifts the limits: %s',
    async (limitsPage) => {
      extension.limitsPage = limitsPage
      const { w } = await pageAt('/connection?volvo=too_many_vehicles')
      expect(w.find('.v-alert').text()).toContain(
        'your account would have more vehicles than it may',
      )
      const lift = w.find('.v-alert a.lift')
      expect(lift.exists() ? lift.attributes('href') : null).toBe(limitsPage)
    },
  )

  it('ignores an unknown outcome', async () => {
    const { w, router } = await pageAt('/connection?volvo=forged')
    expect(w.find('.v-alert').exists()).toBe(false)
    await vi.waitFor(() => expect(router.currentRoute.value.query).toEqual({}))
  })

  it("tells the outcome of another brand's sign-in in its tab, once", async () => {
    brands.sections.tesla = { render: () => h('section', { class: 'fleet' }, 'Sign in with Tesla') }
    const { w, router } = await pageAt('/connection?tesla=connected')
    expect(w.find('.v-alert').text()).toContain('Signed in with Tesla')
    await vi.waitFor(() =>
      expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('Tesla'),
    )
    await vi.waitFor(() => expect(router.currentRoute.value.query).toEqual({}))
  })

  it.each([
    ['no_vehicle', 'Your Tesla account has no vehicle'],
    ['too_many_vehicles', 'your account would have more vehicles than it may'],
  ])("warns of another brand's sign-in that failed: %s", async (outcome, text) => {
    const { w } = await pageAt(`/connection?tesla=${outcome}`)
    expect(w.find('.v-alert').text()).toContain(text)
  })

  it('tells the outcome of a sign-in that comes back to the page already shown', async () => {
    const { w, router } = await pageAt('/connection?volvo=connected')
    await vi.waitFor(() => expect(router.currentRoute.value.query).toEqual({}))
    await router.push('/connection?polestar=no_vehicle')
    await flushPromises()
    expect(w.find('.v-alert').text()).toContain('Your Polestar account has no vehicle')
    await vi.waitFor(() =>
      expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('Polestar'),
    )
    await vi.waitFor(() => expect(router.currentRoute.value.query).toEqual({}))
  })

  it("keeps the tab the URL names over the sign-in's", async () => {
    const { w, router } = await pageAt('/connection?volvo=connected#polestar')
    expect(w.find('.v-alert').text()).toContain('Volvo ID connected')
    expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('Polestar')
    await vi.waitFor(() => expect(router.currentRoute.value.query).toEqual({}))
    expect(router.currentRoute.value.hash).toBe('#polestar')
  })

  it('keeps an outcome that comes with another vehicle', async () => {
    const props = reactive<{ vehicle?: string }>({ vehicle: 'v1' })
    const router = testRouter()
    await router.push('/connection?vehicle=v1')
    const { wrapper: w } = mountWith(ConnectionPage, { router, props })
    await flushPromises()
    await router.push('/connection?tesla=connected')
    props.vehicle = undefined
    await flushPromises()
    expect(w.find('.v-alert').text()).toContain('Signed in with Tesla')
    await vi.waitFor(() => expect(router.currentRoute.value.query).toEqual({}))
  })

  it("forgets a sign-in's outcome on the way to another vehicle's tab", async () => {
    // The route's props, as the router gives them to the page it keeps.
    const props = reactive<{ vehicle?: string }>({})
    const router = testRouter()
    await router.push('/connection?polestar=connected')
    const { wrapper: w } = mountWith(ConnectionPage, { router, props })
    await flushPromises()
    await vi.waitFor(() => expect(router.currentRoute.value.hash).toBe('#polestar'))
    expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('Polestar')
    await router.push('/connection?vehicle=v1')
    props.vehicle = 'v1'
    await flushPromises()
    expect(w.find('.v-alert').exists()).toBe(false)
    expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('Volvo')
  })

  it("ignores a refused key from another brand's sign-in", async () => {
    const { w } = await pageAt('/connection?polestar=key_refused')
    expect(w.find('.v-alert').exists()).toBe(false)
    await vi.waitFor(() =>
      expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('Polestar'),
    )
  })

  it("shows an extension's section in place of the brand's own, its tab whatever the flag", async () => {
    flag.tesla = false
    brands.sections.tesla = { render: () => h('section', { class: 'fleet' }, 'Sign in with Tesla') }
    const w = await page()
    expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toEqual([
      'Volvo needs your attention',
      'Polestar needs your attention',
      'Tesla',
    ])
    await w.findAll('[role="tab"]')[2]?.trigger('click')
    await vi.waitFor(() => expect(w.find('#connection-panel-tesla .fleet').exists()).toBe(true))
    const tesla = w.find('#connection-panel-tesla')
    expect(tesla.find('.fleet').text()).toBe('Sign in with Tesla')
    expect(tesla.find('#connection-tesla-title').exists()).toBe(false)
    expect(tesla.find('.tesla-off').exists()).toBe(false)
    // The other brands keep the core's.
    expect(w.find('#connection-volvo-title').exists()).toBe(true)
  })

  it("shows an extension's section in place of the Owner API's form, its flag on", async () => {
    brands.sections.tesla = { render: () => h('section', { class: 'fleet' }, 'Sign in with Tesla') }
    const { w } = await pageAt('/connection#tesla')
    const tesla = w.find('#connection-panel-tesla')
    expect(tesla.find('.fleet').exists()).toBe(true)
    expect(tesla.find('#tesla-refresh-token').exists()).toBe(false)
  })

  describe('BMW', () => {
    const bmwCar = (collection: Partial<NonNullable<Vehicle['collection']>> = {}): Vehicle => {
      const [car] = items
      if (!car?.collection) throw new Error('fixture')
      return {
        ...car,
        id: 'bmw-1',
        connection: { ...car.connection, provider: 'bmw', credential: 'set', api_key: null },
        collection: { ...car.collection, quota: [], last_failure: null, ...collection },
      }
    }

    it('has a tab while its flag is on, with its form and no dot', async () => {
      flag.bmw = true
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toEqual([
        'Volvo needs your attention',
        'Polestar needs your attention',
        'Tesla',
        'BMW',
      ])
      // Out of beta, as Tesla: no tab says so.
      expect(w.find('[role="tab"] .beta').exists()).toBe(false)
      await w.findAll('[role="tab"]')[3]?.trigger('click')
      await vi.waitFor(() => expect(w.find('#connection-panel-bmw .bmw-form').exists()).toBe(true))
      const panel = w.find('#connection-panel-bmw')
      expect(panel.findAll('h2').map((h) => plain(h.text()))).toEqual(['BMW CarData'])
      expect(panel.find('#bmw-client-id').exists()).toBe(true)
      expect(panel.find('.bmw-off').exists()).toBe(false)
    })

    it('opens from the hash', async () => {
      flag.bmw = true
      const { w } = await pageAt('/connection#bmw')
      expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('BMW')
    })

    it('has no tab while its flag is off, and nothing of BMW is connected', async () => {
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).not.toContain('BMW')
      expect(w.find('#connection-panel-bmw').exists()).toBe(false)
    })

    it('keeps its tab while its flag is off for an account that connected it, and says why', async () => {
      mocks.fetchConnection.mockResolvedValue({
        ...selfHosted,
        bmw: { last4: 'c1d0', set_at: '2026-09-28T05:00:20Z', refused_at: null },
      })
      const { w } = await pageAt('/connection#bmw')
      const panel = w.find('#connection-panel-bmw')
      expect(panel.find('.bmw-off').text()).toContain('BMW is not offered on this instance')
      expect(panel.find('.bmw-form').exists()).toBe(false)
    })

    it('reads a BMW in its tab, whatever the flag, as the vehicle it was opened from', async () => {
      mocks.fetchVehicles.mockResolvedValue([bmwCar()])
      const w = await page({ vehicle: 'bmw-1' })
      expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('BMW')
      const v = w.find('#connection-panel-bmw .vehicle-collection')
      expect(v.find('.state').text()).toBe('Read normally')
      expect(w.find('#connection-panel-bmw .bmw-off').exists()).toBe(true)
    })

    it('tells a BMW whose connection was refused', async () => {
      flag.bmw = true
      mocks.fetchVehicles.mockResolvedValue([
        {
          ...bmwCar(),
          connection: { ...bmwCar().connection, credential: 'refused' },
          collection: { ...bmwCar().collection, next_read_at: null } as Vehicle['collection'],
        },
      ])
      const w = await page({ vehicle: 'bmw-1' })
      const v = w.find('#connection-panel-bmw .vehicle-collection')
      expect(v.find('.state').text()).toBe('Not read: BMW refused the connection')
      expect(facts(v.find('dl'))).toMatchObject({
        'Next reading': 'None until BMW is connected again',
      })
      expect(w.find('[role="tab"][aria-selected="true"] .attention').exists()).toBe(true)
    })

    it('tells a stream another application holds, and leads to the MQTT settings', async () => {
      flag.bmw = true
      mocks.fetchVehicles.mockResolvedValue([
        bmwCar({
          last_failure: {
            at: '2026-09-28T07:04:00Z',
            endpoint: 'stream',
            status: null,
            kind: 'stream_held',
          },
        }),
      ])
      const w = await page({ vehicle: 'bmw-1' })
      const v = w.find('#connection-panel-bmw .vehicle-collection')
      expect(facts(v.find('dl'))['Latest failure']).toContain(
        'Stream held by another application (Home Assistant, evcc)',
      )
      const hint = v.find('.stream-held')
      expect(hint.text()).toContain('BMW allows one at a time')
      expect(hint.text()).toContain('republish your car to your MQTT broker')
      expect(hint.find('a.mqtt').attributes('href')).toBe('/settings/integrations')
    })

    it('stops telling a stream held once its failure is old', async () => {
      flag.bmw = true
      mocks.fetchVehicles.mockResolvedValue([
        bmwCar({
          last_failure: {
            // Older than streamHeldFor: the collector tells a stream held every minute.
            at: '2026-09-28T06:59:59Z',
            endpoint: 'stream',
            status: null,
            kind: 'stream_held',
          },
        }),
      ])
      const w = await page({ vehicle: 'bmw-1' })
      expect(w.find('#connection-panel-bmw .stream-held').exists()).toBe(false)
    })
  })

  describe('Pleos', () => {
    const kiaCar = (collection: Partial<NonNullable<Vehicle['collection']>> = {}): Vehicle => {
      const [car] = items
      if (!car?.collection) throw new Error('fixture')
      return {
        ...car,
        id: 'kia-1',
        connection: { ...car.connection, provider: 'pleos_kia', credential: 'set', api_key: null },
        collection: { ...car.collection, quota: [], last_failure: null, ...collection },
      }
    }

    it('has a tab per make, Hyundai, Kia, Genesis, marked beta, while its flag is on, each with its key', async () => {
      flag.pleos = true
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toEqual([
        'Volvo needs your attention',
        'Polestar needs your attention',
        'Tesla',
        'Hyundai Beta',
        'Kia Beta',
        'Genesis Beta',
      ])
      await w.find('#connection-tab-kia').trigger('click')
      await vi.waitFor(() =>
        expect(w.find('#connection-panel-kia .pleos-form').exists()).toBe(true),
      )
      const panel = w.find('#connection-panel-kia')
      expect(panel.findAll('h2').map((h) => plain(h.text()))).toEqual(['Your Kia key'])
      // The fields of its own key only: no other make in sight.
      expect(panel.find('#pleos-kia-client-id').exists()).toBe(true)
      expect(panel.find('#pleos-hyundai-client-id').exists()).toBe(false)
      expect(panel.text()).not.toContain('Hyundai')
      expect(panel.find('.pleos-off').exists()).toBe(false)
    })

    it('opens the first make the account reads for a link to the old tab of the three', async () => {
      flag.pleos = true
      mocks.fetchConnection.mockResolvedValue({
        ...selfHosted,
        pleos: {
          hyundai: null,
          kia: {
            last4: '-dev',
            set_at: '2026-09-28T05:00:00Z',
            expires_at: '2026-12-27T05:00:00Z',
            refused_at: null,
          },
          genesis: null,
        },
      })
      const { w } = await pageAt('/connection#pleos')
      expect(w.find('[role="tab"][aria-selected="true"]').text()).toContain('Kia')
    })

    // The key's expiry is an estimate: two weeks before, its tab asks for a new one.
    it("puts a dot on the make's tab when its key is to be renewed", async () => {
      flag.pleos = true
      vi.setSystemTime(Date.parse('2026-12-14T06:00:00Z'))
      mocks.fetchConnection.mockResolvedValue({
        ...selfHosted,
        pleos: {
          hyundai: null,
          kia: {
            last4: '-dev',
            set_at: '2026-09-28T05:00:00Z',
            expires_at: '2026-12-27T05:00:00Z',
            refused_at: null,
          },
          genesis: null,
        },
      })
      const w = await page()
      const tabs = w.findAll('[role="tab"]').map((t) => plain(t.text()))
      expect(tabs).toContain('Kia Beta needs your attention')
      expect(tabs).toContain('Hyundai Beta')
    })

    it('has no tab while its flag is off for an account without a key nor a car of it', async () => {
      // What the API answers of an account without a key: the three brands, each null.
      mocks.fetchConnection.mockResolvedValue({
        ...selfHosted,
        pleos: { hyundai: null, kia: null, genesis: null },
      })
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).not.toContain('Kia Beta')
      expect(w.find('#connection-panel-kia').exists()).toBe(false)
    })

    it('keeps its tab while its flag is off for an account that has a key of it', async () => {
      mocks.fetchConnection.mockResolvedValue({
        ...selfHosted,
        pleos: {
          hyundai: null,
          kia: {
            last4: '-dev',
            set_at: '2026-09-28T05:00:00Z',
            expires_at: '2026-12-27T05:00:00Z',
            refused_at: null,
          },
          genesis: null,
        },
      })
      const w = await page()
      // Kia's only: the other makes have neither key nor car.
      const tabs = w.findAll('[role="tab"]').map((t) => plain(t.text()))
      expect(tabs).toContain('Kia Beta')
      expect(tabs).not.toContain('Hyundai Beta')
      // The key stays told and can be removed; no key is taken.
      await w.find('#connection-tab-kia').trigger('click')
      await vi.waitFor(() => expect(w.find('#connection-panel-kia .pleos-off').exists()).toBe(true))
      const panel = w.find('#connection-panel-kia')
      expect(panel.find('.delete-credential').exists()).toBe(true)
      expect(panel.find('.toggle').exists()).toBe(false)
      expect(panel.find('.credential-form').exists()).toBe(false)
    })

    it('keeps its tab while its flag is off for an account that has a car of it, which stays read from before', async () => {
      mocks.fetchVehicles.mockResolvedValue([kiaCar()])
      const w = await page({ vehicle: 'kia-1' })
      expect(plain(w.find('[role="tab"][aria-selected="true"]').text())).toBe('Kia Beta')
      // The flag off: no key is taken, why is said.
      expect(w.find('.pleos-off').text()).toContain('Kia is turned off on this instance')
    })

    it('tells a car whose key was refused, without another brand in sight', async () => {
      flag.pleos = true
      mocks.fetchVehicles.mockResolvedValue([
        {
          ...kiaCar(),
          connection: { ...kiaCar().connection, credential: 'refused' },
          collection: { ...kiaCar().collection, next_read_at: null } as Vehicle['collection'],
        },
      ])
      const w = await page({ vehicle: 'kia-1' })
      const v = w.find('#connection-panel-kia .vehicle-collection')
      expect(v.find('.state').text()).toBe('Not read: Pleos refused the key')
      expect(facts(v.find('dl'))['Next reading']).toBe('None until a Pleos key is given')
      expect(w.find('[role="tab"][aria-selected="true"] .attention').exists()).toBe(true)
    })

    it('tells a key another application reads with, and leads to the MQTT settings', async () => {
      flag.pleos = true
      mocks.fetchVehicles.mockResolvedValue([
        kiaCar({
          last_failure: {
            at: '2026-09-28T07:04:00Z',
            endpoint: 'batteries',
            status: 403,
            kind: 'key_shared',
          },
        }),
      ])
      const w = await page({ vehicle: 'kia-1' })
      const v = w.find('#connection-panel-kia .vehicle-collection')
      expect(facts(v.find('dl'))['Latest failure']).toContain('Key shared with another application')
      const hint = v.find('.key-shared')
      expect(hint.text()).toContain('The API allows only one reader at a time')
      expect(hint.text()).toContain('republish your car to your MQTT broker')
      expect(hint.find('a.mqtt').attributes('href')).toBe('/settings/integrations')
    })
  })

  describe('Škoda', () => {
    const skodaKey = (k: Partial<NonNullable<ConnectionSettings['skoda']>> = {}) => ({
      last4: '-key',
      set_at: '2026-09-01T07:00:00Z',
      expires_at: '2027-09-01T07:00:00Z',
      refused_at: null,
      ...k,
    })
    const skodaCar = (): Vehicle => {
      const [car] = items
      if (!car?.collection) throw new Error('fixture')
      return {
        ...car,
        id: 'skoda-1',
        vin: 'TMBJC9NY0RF000001',
        connection: { ...car.connection, provider: 'skoda', credential: 'set', api_key: null },
        collection: { ...car.collection, quota: [], last_failure: null },
      }
    }

    it('has a tab marked beta while its flag is on, with its form and no dot', async () => {
      flag.skoda = true
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toEqual([
        'Volvo needs your attention',
        'Polestar needs your attention',
        'Tesla',
        'Škoda Beta',
      ])
      await w.find('#connection-tab-skoda').trigger('click')
      await vi.waitFor(() =>
        expect(w.find('#connection-panel-skoda .skoda-form').exists()).toBe(true),
      )
      const panel = w.find('#connection-panel-skoda')
      expect(panel.findAll('h2').map((h) => plain(h.text()))).toEqual(['Your MyŠkoda key'])
      expect(panel.find('#skoda-api-key').exists()).toBe(true)
      expect(panel.find('.skoda-off').exists()).toBe(false)
    })

    it('fills the VINs of the account’s Škodas in', async () => {
      flag.skoda = true
      mocks.fetchVehicles.mockResolvedValue([...items, skodaCar()])
      mocks.fetchConnection.mockResolvedValue({ ...selfHosted, skoda: skodaKey() })
      const { w } = await pageAt('/connection#skoda')
      await w.find('#connection-panel-skoda .toggle').trigger('click')
      await vi.waitFor(() =>
        expect((w.find('#skoda-vins').element as HTMLTextAreaElement | null)?.value).toBe(
          'TMBJC9NY0RF000001',
        ),
      )
    })

    it('puts a dot on its tab when its key expires within two weeks', async () => {
      flag.skoda = true
      mocks.fetchConnection.mockResolvedValue({
        ...selfHosted,
        skoda: skodaKey({ expires_at: '2026-10-05T07:00:00Z' }),
      })
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toContain(
        'Škoda Beta needs your attention',
      )
    })

    it('keeps its tab while its flag is off for an account that has a key', async () => {
      mocks.fetchConnection.mockResolvedValue({ ...selfHosted, skoda: skodaKey() })
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toContain('Škoda Beta')
      await w.find('#connection-tab-skoda').trigger('click')
      await vi.waitFor(() =>
        expect(w.find('#connection-panel-skoda .skoda-off').exists()).toBe(true),
      )
      const panel = w.find('#connection-panel-skoda')
      expect(panel.find('.delete-credential').exists()).toBe(true)
      expect(panel.find('.toggle').exists()).toBe(false)
    })
  })

  describe('Renault', () => {
    const renaultSignIn = (k: Partial<NonNullable<ConnectionSettings['renault']>> = {}) => ({
      last4: '1a2b',
      set_at: '2026-09-01T07:00:00Z',
      refused_at: null,
      ...k,
    })
    const renaultCar = (): Vehicle => {
      const [car] = items
      if (!car?.collection) throw new Error('fixture')
      return {
        ...car,
        id: 'renault-1',
        vin: 'VF1AG000000000001',
        connection: { ...car.connection, provider: 'renault', credential: 'set', api_key: null },
        collection: { ...car.collection, quota: [], last_failure: null },
      }
    }

    it('has a tab marked beta while its flag is on, with its form and no dot', async () => {
      flag.renault = true
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toEqual([
        'Volvo needs your attention',
        'Polestar needs your attention',
        'Tesla',
        'Renault Beta',
      ])
      await w.find('#connection-tab-renault').trigger('click')
      await vi.waitFor(() =>
        expect(w.find('#connection-panel-renault .renault-form').exists()).toBe(true),
      )
      const panel = w.find('#connection-panel-renault')
      expect(panel.findAll('h2').map((h) => plain(h.text()))).toEqual(['Your My Renault account'])
      expect(panel.find('#renault-email').exists()).toBe(true)
      expect(panel.find('.renault-off').exists()).toBe(false)
    })

    it('has no tab while its flag is off, without a sign-in nor a Renault', async () => {
      const w = await page()
      expect(w.find('#connection-tab-renault').exists()).toBe(false)
    })

    it('is the tab of a vehicle read through My Renault, Dacias and Alpines too', async () => {
      mocks.fetchVehicles.mockResolvedValue([...items, renaultCar()])
      const w = await page()
      expect(w.find('#connection-tab-renault').exists()).toBe(true)
    })

    it('puts a dot on its tab once Renault refused the sign-in', async () => {
      flag.renault = true
      mocks.fetchConnection.mockResolvedValue({
        ...selfHosted,
        renault: renaultSignIn({ refused_at: '2026-09-28T05:30:00Z' }),
      })
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toContain(
        'Renault Beta needs your attention',
      )
    })

    it('keeps its tab while its flag is off for an account that has a sign-in', async () => {
      mocks.fetchConnection.mockResolvedValue({ ...selfHosted, renault: renaultSignIn() })
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toContain('Renault Beta')
      await w.find('#connection-tab-renault').trigger('click')
      await vi.waitFor(() =>
        expect(w.find('#connection-panel-renault .renault-off').exists()).toBe(true),
      )
      const panel = w.find('#connection-panel-renault')
      expect(panel.find('.delete-connection').exists()).toBe(true)
      expect(panel.find('.toggle').exists()).toBe(false)
    })
  })
  describe('Ford', () => {
    const fordConnection = (k: Partial<NonNullable<ConnectionSettings['ford']>> = {}) => ({
      last4: 'abcd',
      set_at: '2026-09-28T05:00:00Z',
      expires_at: '2027-09-28T05:00:00Z',
      refused_at: null,
      ...k,
    })

    it('has a tab marked beta while its flag is on, with its form and no dot', async () => {
      flag.ford = true
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toEqual([
        'Volvo needs your attention',
        'Polestar needs your attention',
        'Tesla',
        'Ford Beta',
      ])
      await w.find('#connection-tab-ford').trigger('click')
      await vi.waitFor(() =>
        expect(w.find('#connection-panel-ford .ford-form').exists()).toBe(true),
      )
      const panel = w.find('#connection-panel-ford')
      expect(panel.findAll('h2').map((h) => plain(h.text()))).toEqual(['Your Ford application'])
      expect(panel.find('#ford-client-id').exists()).toBe(true)
      expect(panel.find<HTMLInputElement>('#ford-redirect').element.value).toBe(
        'http://localhost/auth/ford/callback',
      )
      expect(panel.find('.ford-off').exists()).toBe(false)
    })

    it('has no tab while its flag is off, without a connection nor a Ford', async () => {
      const w = await page()
      expect(w.find('#connection-tab-ford').exists()).toBe(false)
    })

    it('puts a dot on its tab once Ford refused the connection, or its year nears its end', async () => {
      flag.ford = true
      for (const k of [
        { refused_at: '2026-09-28T05:30:00Z' },
        { expires_at: '2026-10-05T00:00:00Z' },
      ]) {
        mocks.fetchConnection.mockResolvedValue({ ...selfHosted, ford: fordConnection(k) })
        const w = await page()
        expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toContain(
          'Ford Beta needs your attention',
        )
        w.unmount()
      }
    })

    it('keeps its tab while its flag is off for an account that has a connection', async () => {
      mocks.fetchConnection.mockResolvedValue({ ...selfHosted, ford: fordConnection() })
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toContain('Ford Beta')
      await w.find('#connection-tab-ford').trigger('click')
      await vi.waitFor(() => expect(w.find('#connection-panel-ford .ford-off').exists()).toBe(true))
      const panel = w.find('#connection-panel-ford')
      expect(panel.find('.delete-connection').exists()).toBe(true)
      expect(panel.find('.toggle').exists()).toBe(false)
    })

    it("tells what Ford's sign-in came back with, in its tab, once", async () => {
      flag.ford = true
      for (const [outcome, text] of [
        ['connected', 'Signed in with Ford: the collector reads your vehicles from its next pass.'],
        ['denied', 'The sign-in was not completed on Ford’s page'],
        ['expired', 'This sign-in to Ford expired or was already used'],
        ['application_refused', 'Ford refused the application’s client ID or secret'],
        ['unavailable', 'Ford did not answer'],
        ['not_offered', 'Ford is not offered to your account'],
        ['no_vehicle', 'Your Ford account has no vehicle Runsten can read'],
      ] as const) {
        const { w, router } = await pageAt(`/connection?ford=${outcome}`)
        await vi.waitFor(() => expect(router.currentRoute.value.hash).toBe('#ford'))
        expect(router.currentRoute.value.query.ford).toBeUndefined()
        expect(w.find('.v-alert').text()).toContain(text)
        w.unmount()
      }
      // An outcome of Ford's alone says nothing of another brand's sign-in.
      const { w } = await pageAt('/connection?tesla=application_refused')
      await flushPromises()
      expect(w.text()).not.toContain('Ford refused the application')
    })
  })
  describe('a connection removed while its source is off', () => {
    // Each source turned off, with a connection made before: its form tells it and removes it,
    // then goes with it.
    const given = { set_at: '2026-09-01T07:00:00Z', refused_at: null }
    const sources = {
      kia: {
        settings: {
          pleos: {
            hyundai: null,
            kia: { last4: '-dev', expires_at: '2026-12-27T05:00:00Z', ...given },
            genesis: null,
          },
        },
        remove: mocks.deletePleosCredential,
        button: '.delete-credential',
        said: 'Key removed.',
      },
      skoda: {
        settings: { skoda: { last4: '-key', expires_at: '2027-09-01T07:00:00Z', ...given } },
        remove: mocks.deleteSkodaCredential,
        button: '.delete-credential',
        said: 'Key removed.',
      },
      renault: {
        settings: { renault: { last4: '1a2b', ...given } },
        remove: mocks.deleteRenault,
        button: '.delete-connection',
        said: 'Sign-in removed.',
      },
      ford: {
        settings: { ford: { last4: 'abcd', expires_at: '2027-09-28T05:00:00Z', ...given } },
        remove: mocks.deleteFord,
        button: '.delete-connection',
        said: 'The Ford connection is removed.',
      },
    }

    for (const [tab, tt] of Object.entries(sources)) {
      it(`${tab}: tells the removal in the page, and focuses the tab that is left`, async () => {
        tt.remove.mockResolvedValue(undefined)
        mocks.fetchConnection.mockResolvedValue({ ...selfHosted, ...tt.settings })
        const w = await page()
        document.body.append(w.element)
        await w.find(`#connection-tab-${tab}`).trigger('click')
        await vi.waitFor(() =>
          expect(w.find(`#connection-panel-${tab} ${tt.button}`).exists()).toBe(true),
        )
        mocks.fetchConnection.mockResolvedValue(selfHosted)
        await w.find(`#connection-panel-${tab} ${tt.button}`).trigger('click')
        await flushPromises()
        document.querySelector<HTMLButtonElement>('.confirm-delete')?.click()
        await vi.waitFor(() => expect(w.find('[role="status"].notice').text()).toBe(tt.said))
        // No car of it: its tab goes with the connection, the focus to the first one left.
        await vi.waitFor(() => expect(w.find(`#connection-tab-${tab}`).exists()).toBe(false))
        await vi.waitFor(() => expect(document.activeElement?.id).toBe('connection-tab-volvo'))
        w.unmount()
      })
    }

    it('tells a connection removed elsewhere, and leaves the focus where it is', async () => {
      mocks.fetchConnection.mockResolvedValue({ ...selfHosted, ...sources.skoda.settings })
      const { wrapper: w, queryClient } = mountWith(ConnectionPage, {})
      await flushPromises()
      document.body.append(w.element)
      const tesla = w.find<HTMLElement>('#connection-tab-tesla').element
      tesla.focus()
      // Removed in another tab, then read again here.
      mocks.fetchConnection.mockResolvedValue(selfHosted)
      await queryClient.invalidateQueries()
      await flushPromises()
      expect(w.find('[role="status"].notice').text()).toBe('Key removed.')
      expect(document.activeElement).toBe(tesla)
      w.unmount()
    })

    it('tells each removal, the same words twice included', async () => {
      const both = { ...sources.kia.settings, ...sources.skoda.settings }
      mocks.fetchConnection.mockResolvedValue({ ...selfHosted, ...both })
      const { wrapper: w, queryClient } = mountWith(ConnectionPage, {})
      await flushPromises()
      const status = w.find('[role="status"].notice').element
      const told: string[] = []
      new MutationObserver(() => {
        if (status.textContent) told.push(status.textContent)
      }).observe(status, { subtree: true, childList: true, characterData: true })
      mocks.fetchConnection.mockResolvedValue({ ...selfHosted, ...sources.skoda.settings })
      await queryClient.invalidateQueries()
      await flushPromises()
      mocks.fetchConnection.mockResolvedValue(selfHosted)
      await queryClient.invalidateQueries()
      await flushPromises()
      expect(told).toEqual(['Key removed.', 'Key removed.'])
      w.unmount()
    })

    it('tells nothing of a source turned on, its connection kept', async () => {
      mocks.fetchConnection.mockResolvedValue({ ...selfHosted, ...sources.skoda.settings })
      const w = await page()
      reactive(flag).skoda = true
      await flushPromises()
      expect(w.find('#connection-tab-skoda').exists()).toBe(true)
      expect(w.find('[role="status"].notice').text()).toBe('')
      w.unmount()
    })
  })

  describe('Demo vehicle', () => {
    const demoCar = (): Vehicle => {
      const [car] = items
      if (!car?.collection) throw new Error('fixture')
      return {
        ...car,
        id: 'demo-1',
        vin: 'YV12ZEL000DEM0001',
        connection: { ...car.connection, provider: 'demo', credential: 'set', api_key: null },
        collection: { ...car.collection, quota: [], last_failure: null },
      }
    }

    it('has a tab while its flag is on, with its form and no dot', async () => {
      flag.demo = true
      const w = await page()
      expect(w.findAll('[role="tab"]').map((t) => plain(t.text()))).toEqual([
        'Volvo needs your attention',
        'Polestar needs your attention',
        'Tesla',
        'Demo',
      ])
      await w.find('#connection-tab-demo').trigger('click')
      await vi.waitFor(() =>
        expect(w.find('#connection-panel-demo .demo-form').exists()).toBe(true),
      )
      const panel = w.find('#connection-panel-demo')
      expect(panel.findAll('h2').map((h) => plain(h.text()))).toEqual(['Demo vehicle'])
      expect(panel.find('.connect').exists()).toBe(true)
      expect(panel.find('.demo-off').exists()).toBe(false)
    })

    it('has no tab while its flag is off, without a demo vehicle', async () => {
      const w = await page()
      expect(w.find('#connection-tab-demo').exists()).toBe(false)
    })

    it('is the tab of the demo vehicle, whatever the flag', async () => {
      mocks.fetchVehicles.mockResolvedValue([...items, demoCar()])
      const w = await page()
      expect(w.find('#connection-tab-demo').exists()).toBe(true)
    })

    it('tells the deletion in the page, and focuses the connect button, or the tab that is left', async () => {
      mocks.deleteDemo.mockResolvedValue(undefined)
      const connected = { ...selfHosted, demo: { set_at: '2026-09-28T05:00:00Z' } }
      for (const on of [true, false]) {
        flag.demo = on
        mocks.fetchConnection.mockResolvedValue(connected)
        const w = await page()
        document.body.append(w.element)
        await w.find('#connection-tab-demo').trigger('click')
        await vi.waitFor(() =>
          expect(w.find('#connection-panel-demo .disconnect').exists()).toBe(true),
        )
        mocks.fetchConnection.mockResolvedValue(selfHosted)
        await w.find('#connection-panel-demo .disconnect').trigger('click')
        await flushPromises()
        document.querySelector<HTMLButtonElement>('.confirm-disconnect')?.click()
        await vi.waitFor(() =>
          expect(w.find('[role="status"].notice').text()).toBe('Demo vehicle disconnected.'),
        )
        await vi.waitFor(() =>
          expect(document.activeElement?.id).toBe(on ? 'demo-connect' : 'connection-tab-volvo'),
        )
        expect(w.find('#connection-tab-demo').exists()).toBe(on)
        w.unmount()
      }
    })

    it('with its flag off, waits for the vehicles to be read again before it focuses a tab', async () => {
      mocks.deleteDemo.mockResolvedValue(undefined)
      mocks.fetchConnection.mockResolvedValue({
        ...selfHosted,
        demo: { set_at: '2026-09-28T05:00:00Z' },
      })
      mocks.fetchVehicles.mockResolvedValue([...items, demoCar()])
      const w = await page()
      document.body.append(w.element)
      await w.find('#connection-tab-demo').trigger('click')
      await vi.waitFor(() =>
        expect(w.find('#connection-panel-demo .disconnect').exists()).toBe(true),
      )
      // The connection is read again at once, the vehicles later: the Demo tab stays while the
      // vehicle is listed, and the focus must not go to it.
      mocks.fetchConnection.mockResolvedValue(selfHosted)
      let listed: (v: Vehicle[]) => void = () => undefined
      mocks.fetchVehicles.mockReturnValue(new Promise<Vehicle[]>((resolve) => (listed = resolve)))
      await w.find('#connection-panel-demo .disconnect').trigger('click')
      await flushPromises()
      document.querySelector<HTMLButtonElement>('.confirm-disconnect')?.click()
      await vi.waitFor(() =>
        expect(w.find('[role="status"].notice').text()).toBe('Demo vehicle disconnected.'),
      )
      await flushPromises()
      expect(w.find('#connection-tab-demo').exists()).toBe(true)
      expect(document.activeElement?.id).not.toBe('connection-tab-demo')
      listed(items)
      await vi.waitFor(() => expect(w.find('#connection-tab-demo').exists()).toBe(false))
      await vi.waitFor(() => expect(document.activeElement?.id).toBe('connection-tab-volvo'))
      w.unmount()
    })

    it('keeps its tab while its flag is off for an account that has one, to disconnect it', async () => {
      mocks.fetchConnection.mockResolvedValue({
        ...selfHosted,
        demo: { set_at: '2026-09-28T05:00:00Z' },
      })
      const w = await page()
      await w.find('#connection-tab-demo').trigger('click')
      await vi.waitFor(() => expect(w.find('#connection-panel-demo .demo-off').exists()).toBe(true))
      const panel = w.find('#connection-panel-demo')
      expect(panel.find('.disconnect').exists()).toBe(true)
      expect(panel.find('.connect').exists()).toBe(false)
    })
  })
})
