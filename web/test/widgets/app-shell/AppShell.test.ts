import { enableAutoUnmount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { h, ref } from 'vue'
import { AppShell } from '@/widgets/app-shell'
import health from '@fixtures/health.json'
import unknown from '@fixtures/health-unknown.json'
import vehicles from '@fixtures/vehicles.json'
import instance from '@fixtures/instance.json'
import withUpdate from '@fixtures/instance-update.json'
import { mountWith, testRouter } from '@test/utils'

const { fetchVehicle, fetchVehicles, fetchConnection, fetchHealth, fetchInstance } = vi.hoisted(
  () => ({
    fetchVehicle: vi.fn(),
    fetchVehicles: vi.fn(),
    fetchConnection: vi.fn(),
    fetchHealth: vi.fn(),
    fetchInstance: vi.fn(),
  }),
)
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  fetchVehicle,
  fetchVehicles,
}))

vi.mock('@/entities/health', async (original) => ({
  ...(await original<typeof import('@/entities/health')>()),
  fetchHealth,
}))

vi.mock('@/entities/instance', async (original) => ({
  ...(await original<typeof import('@/entities/instance')>()),
  fetchInstance,
}))

vi.mock('@/entities/connection', async (original) => ({
  ...(await original<typeof import('@/entities/connection')>()),
  fetchConnection,
}))

// The extensions' notices and menu items: none in the public build, some in a test.
const { notices, items, attentions, build } = vi.hoisted(() => ({
  notices: [] as unknown[],
  items: [] as unknown[],
  attentions: [] as unknown[],
  build: { releaseAttention: true },
}))
vi.mock('@/widgets/app-shell/extensions', () => ({
  extensionNotices: notices,
  extensionMenuItems: items,
  extensionAttention: attentions,
  get releaseAttention() {
    return build.releaseAttention
  },
}))

const display = vi.hoisted(() => ({ xs: false }))
vi.mock('vuetify', async (original) => {
  const v = await original<typeof import('vuetify')>()
  const { ref } = await import('vue')
  return { ...v, useDisplay: () => ({ ...v.useDisplay(), xs: ref(display.xs) }) }
})

// A shell left mounted would keep listening, and take the keys first.
enableAutoUnmount(afterEach)

beforeEach(() => {
  notices.length = 0
  items.length = 0
  attentions.length = 0
  build.releaseAttention = true
  display.xs = false
  fetchVehicle.mockReset()
  fetchVehicle.mockResolvedValue(vehicles.items[0])
  fetchVehicles.mockReset()
  fetchVehicles.mockResolvedValue(vehicles.items)
  fetchConnection.mockReset()
  fetchConnection.mockResolvedValue({ polestar: null })
  fetchHealth.mockReset()
  fetchHealth.mockResolvedValue(unknown)
  fetchInstance.mockReset()
  fetchInstance.mockResolvedValue(instance)
})

// menuItem opens the user menu and gives its item: the menu is teleported to the body.
async function menuItem(wrapper: VueWrapper, name: string) {
  await wrapper.find('button.user-menu').trigger('click')
  await flushPromises()
  return [...document.querySelectorAll<HTMLAnchorElement>(`a.${name}`)].at(-1)
}

async function shell(props: { vehicle?: string } = {}, path = '/', item = 'settings') {
  const router = testRouter()
  await router.push(path)
  const { wrapper } = mountWith(AppShell, { props, router, attachTo: document.body })
  await flushPromises()
  return { wrapper, link: await menuItem(wrapper, item) }
}

describe('AppShell', () => {
  // The account's settings belong to no vehicle.
  it('leads to the settings from the user menu, keeping no vehicle', async () => {
    const { link } = await shell({ vehicle: 'v1' })
    expect(link?.getAttribute('href')).toBe('/settings')
    expect(link?.querySelector('.v-list-item-title')?.textContent).toBe('Settings')
  })

  it('leads to the connection from the user menu, keeping the vehicle', async () => {
    const { link } = await shell({ vehicle: 'v1' }, '/', 'connection')
    expect(link?.getAttribute('href')).toBe('/connection?vehicle=v1')
    expect(link?.querySelector('.v-list-item-title')?.textContent).toBe('Connection')
  })

  it('keeps the vehicle within the connection, on a phone too', async () => {
    display.xs = true
    const { link } = await shell({}, '/connection?vehicle=v1', 'connection')
    expect(link?.getAttribute('href')).toBe('/connection?vehicle=v1')
  })

  it('puts a dot on the menu and on the connection when a vehicle is not read', async () => {
    const { wrapper, link } = await shell({}, '/', 'connection')
    const label = 'The connection needs your attention'
    const button = wrapper.find('button.user-menu')
    const description = button.attributes('aria-describedby')
    expect(document.getElementById(String(description))?.textContent).toBe(label)
    expect(link?.querySelector('.attention-dot')?.textContent).toBe(label)
  })

  // Before the collector's first pass, nothing failed yet.
  it('puts no dot while no vehicle needs the user', async () => {
    fetchVehicles.mockResolvedValue([vehicles.items[2]])
    const { wrapper } = await shell({}, '/', 'connection')
    expect(wrapper.find('button.user-menu').attributes('aria-describedby')).toBeUndefined()
    expect(document.querySelector('.attention-dot')).toBeNull()
  })

  // A credential forgotten expires: the reminder reaches every page, not only the connection.
  it('puts a dot on the menu and on the connection when the Polestar credential is to be renewed', async () => {
    fetchVehicles.mockResolvedValue([vehicles.items[2]])
    const expiresAt = new Date(Date.now() + 3 * 24 * 60 * 60_000).toISOString()
    fetchConnection.mockResolvedValue({
      polestar: {
        last4: '0123',
        set_at: '2026-09-28T05:00:00Z',
        expires_at: expiresAt,
        refused_at: null,
      },
    })
    const { wrapper, link } = await shell({}, '/', 'connection')
    expect(wrapper.find('button.user-menu').attributes('aria-describedby')).toBeDefined()
    expect(link?.querySelector('.attention-dot')?.textContent).toBe(
      'The connection needs your attention',
    )
  })

  it('puts a dot on the menu and on the connection when a Pleos key is to be renewed', async () => {
    fetchVehicles.mockResolvedValue([vehicles.items[2]])
    const expiresAt = new Date(Date.now() + 3 * 24 * 60 * 60_000).toISOString()
    fetchConnection.mockResolvedValue({
      pleos: {
        hyundai: null,
        kia: {
          last4: '-dev',
          set_at: '2026-09-28T05:00:00Z',
          expires_at: expiresAt,
          refused_at: null,
        },
        genesis: null,
      },
    })
    const { wrapper, link } = await shell({}, '/', 'connection')
    expect(wrapper.find('button.user-menu').attributes('aria-describedby')).toBeDefined()
    expect(link?.querySelector('.attention-dot')?.textContent).toBe(
      'The connection needs your attention',
    )
  })

  it('warns on the pages of a vehicle that nothing new is read', async () => {
    fetchVehicle.mockResolvedValue(vehicles.items[1])
    const router = testRouter()
    await router.push('/')
    const { wrapper } = mountWith(AppShell, { props: { vehicle: vehicles.items[1]?.id }, router })
    await flushPromises()
    expect(fetchVehicle).toHaveBeenCalledWith(vehicles.items[1]?.id)
    expect(wrapper.find('.collection-notice').text()).toContain('Re-authentication required')
  })

  it("tells the extensions' notices first, on every page", async () => {
    notices.push(
      { render: () => h('p', { class: 'extension-notice' }, 'Pay') },
      { render: () => null },
    )
    fetchVehicle.mockResolvedValue(vehicles.items[1])
    const router = testRouter()
    await router.push('/')
    const { wrapper } = mountWith(AppShell, { props: { vehicle: vehicles.items[1]?.id }, router })
    await flushPromises()
    const shell = wrapper.find('.shell')
    expect(shell.find('.extension-notice').text()).toBe('Pay')
    expect(shell.element.firstElementChild?.className).toBe('extension-notice')
  })

  it("lists the extensions' items in the user menu, after the connection", async () => {
    items.push({ render: () => h('a', { class: 'v-list-item extension-item', href: '/plans' }) })
    const { link } = await shell({}, '/', 'extension-item')
    expect(link?.getAttribute('href')).toBe('/plans')
    // Each in a listitem of its own, as the menu's rows.
    expect(link?.parentElement?.getAttribute('role')).toBe('listitem')
    expect(link?.parentElement?.previousElementSibling?.querySelector('.connection')).not.toBeNull()
  })

  it('puts a dot on the menu when an extension asks, not on the connection', async () => {
    fetchVehicles.mockResolvedValue([vehicles.items[2]])
    attentions.push(
      () => ref(undefined),
      () => ref('Something new'),
    )
    const { wrapper } = await shell({}, '/', 'connection')
    const description = wrapper.find('button.user-menu').attributes('aria-describedby')
    expect(document.getElementById(String(description))?.textContent).toBe('Something new')
    expect(document.querySelector('a.connection .attention-dot')).toBeNull()
  })

  it("tells the connection's attention before an extension's", async () => {
    attentions.push(() => ref('Something new'))
    const { wrapper } = await shell({}, '/', 'connection')
    const description = wrapper.find('button.user-menu').attributes('aria-describedby')
    expect(document.getElementById(String(description))?.textContent).toBe(
      'The connection needs your attention',
    )
  })

  // The pages under a vehicle rely on the bar to name it, the account's keep it.
  // A newer release, when the instance checks for them: a dot on the menu and on the
  // settings, which lead to About Runsten; after the connection's, which the user acts on.
  it('puts a dot on the menu and on the settings while a newer release is out', async () => {
    fetchVehicles.mockResolvedValue([vehicles.items[2]])
    fetchInstance.mockResolvedValue(withUpdate)
    const { wrapper, link } = await shell()
    const label = 'A newer release of Runsten is out'
    const description = wrapper.find('button.user-menu').attributes('aria-describedby')
    expect(document.getElementById(String(description))?.textContent).toBe(label)
    expect(link?.querySelector('.attention-dot')?.textContent).toBe(label)
    expect(document.querySelector('a.connection .attention-dot')).toBeNull()
  })

  it('puts no dot once the instance runs the latest release', async () => {
    fetchVehicles.mockResolvedValue([vehicles.items[2]])
    const { wrapper } = await shell()
    expect(fetchInstance).toHaveBeenCalled()
    expect(wrapper.find('button.user-menu').attributes('aria-describedby')).toBeUndefined()
    expect(document.querySelector('.attention-dot')).toBeNull()
  })

  it("tells the connection's attention before a newer release", async () => {
    fetchInstance.mockResolvedValue(withUpdate)
    const { wrapper } = await shell()
    const description = wrapper.find('button.user-menu').attributes('aria-describedby')
    expect(document.getElementById(String(description))?.textContent).toBe(
      'The connection needs your attention',
    )
    expect(document.querySelector('a.settings .attention-dot')?.textContent).toBe(
      'A newer release of Runsten is out',
    )
  })

  it('reads nothing of the release where the build leaves it out', async () => {
    fetchVehicles.mockResolvedValue([vehicles.items[2]])
    fetchInstance.mockResolvedValue(withUpdate)
    build.releaseAttention = false
    const { wrapper } = await shell()
    expect(fetchInstance).not.toHaveBeenCalled()
    expect(wrapper.find('button.user-menu').attributes('aria-describedby')).toBeUndefined()
  })

  it('names the vehicle in the bar, on its pages and beyond them', async () => {
    const [, second, third] = vehicles.items
    const router = testRouter()
    await router.push(`/vehicles/${third?.id}`)
    const onIts = mountWith(AppShell, { props: { vehicle: third?.id }, router })
    await flushPromises()
    expect(onIts.wrapper.find('button.vehicle-menu').text()).toBe(
      'EX30 Single Motor Extended Range · 2024',
    )
    onIts.wrapper.unmount()

    // The one seen last, not the first.
    await router.push('/settings')
    const beyond = mountWith(AppShell, { router })
    await flushPromises()
    expect(beyond.wrapper.find('button.vehicle-menu').text()).toBe(
      'EX30 Single Motor Extended Range · 2024',
    )
    expect(beyond.wrapper.find('nav[aria-label="Vehicle"]').exists()).toBe(false)
    beyond.wrapper.unmount()

    // One the connection was opened from comes first.
    await router.push(`/connection?vehicle=${second?.id}`)
    const connection = mountWith(AppShell, { router })
    await flushPromises()
    expect(connection.wrapper.find('button.vehicle-menu').text()).toBe(second?.vin)
  })

  // A long label (a Polestar 4's variant) truncates within the bound, rather than pushing
  // the account's menu out of the bar: the v-menu gives its class to its overlay, so the
  // bound is an element of its own around the button.
  it('bounds the vehicle menu, whatever its label', async () => {
    const { wrapper } = await shell()
    expect(wrapper.find('.picker button.vehicle-menu').exists()).toBe(true)
  })

  it('names no vehicle without one', async () => {
    fetchVehicles.mockResolvedValue([])
    const { wrapper } = await shell()
    expect(wrapper.find('button.vehicle-menu').exists()).toBe(false)
    expect(wrapper.find('.wordmark').classes()).not.toContain('d-sr-only')
  })

  // One banner: the tabs' bar is a navigation, not a second header.
  it.each([false, true])('keeps the tabs out of a header, on a phone: %s', async (xs) => {
    display.xs = xs
    const router = testRouter()
    await router.push('/vehicles/v1')
    const { wrapper } = mountWith(AppShell, { props: { vehicle: 'v1' }, router })
    await flushPromises()
    expect(wrapper.findAll('header')).toHaveLength(1)
    expect(wrapper.find('header nav[aria-label="Vehicle"]').exists()).toBe(false)
  })

  it('warns of nothing without a vehicle', async () => {
    await shell()
    expect(fetchVehicle).not.toHaveBeenCalled()
    expect(fetchHealth).not.toHaveBeenCalled()
  })
})

describe('AppShell tabs', () => {
  async function tabs(path: string) {
    const router = testRouter()
    await router.push(path)
    const { wrapper } = mountWith(AppShell, { props: { vehicle: 'v1' }, router })
    await flushPromises()
    return wrapper
  }

  it('leads to the health second, current on the battery too', async () => {
    const w = await tabs('/vehicles/v1/battery')
    const links = w.findAll('nav a')
    expect(links.map((a) => a.text())).toEqual(['State', 'Health', 'Trips', 'Charges', 'Stats'])
    expect(links[1]?.attributes('href')).toBe('/vehicles/v1/health')
    expect(links[1]?.attributes('aria-current')).toBe('page')
  })

  // A dot that the vehicle needs attention, from every page of it; the tab's name stays
  // its label, the dot describes it.
  it('puts a dot on the health when something needs attention', async () => {
    fetchHealth.mockResolvedValue(health)
    const w = await tabs('/vehicles/v1/trips')
    expect(fetchHealth).toHaveBeenCalledWith('v1')
    const tab = w.findAll('nav a')[1]
    expect(tab?.attributes('aria-describedby')).toBe('health-attention')
    const dot = tab?.find('#health-attention')
    expect(dot?.attributes('aria-hidden')).toBe('true')
    expect(dot?.text()).toBe('Needs attention')
  })

  it('puts no dot while nothing of the health is known', async () => {
    const w = await tabs('/vehicles/v1')
    expect(w.findAll('nav a')[1]?.attributes('aria-describedby')).toBeUndefined()
    expect(w.find('.tab-dot').exists()).toBe(false)
  })
})

describe('AppShell shortcuts', () => {
  it('names the key of each tab, and shows them while Shift is held', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const router = testRouter()
    await router.push('/vehicles/v1')
    const { wrapper } = mountWith(AppShell, { props: { vehicle: 'v1' }, router })
    await flushPromises()
    const tabs = wrapper.findAll('nav a')
    expect(tabs.map((a) => a.attributes('aria-keyshortcuts'))).toEqual(['1', '2', '3', '4', '5'])
    expect(wrapper.find('.key-hint').exists()).toBe(false)

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Shift', code: 'ShiftLeft' }))
    vi.runAllTimers()
    await flushPromises()
    expect(wrapper.findAll('.key-hint').map((k) => k.text())).toEqual(['1', '2', '3', '4', '5'])
    // The tab's name stays its label alone.
    expect(tabs[1]?.find('.key-hint').attributes('aria-hidden')).toBe('true')
    wrapper.unmount()
    vi.useRealTimers()
  })

  it('names the key of the settings in the menu', async () => {
    const { link } = await shell()
    expect(link?.getAttribute('aria-keyshortcuts')).toBe(',')
    expect(link?.querySelector('.menu-key')?.getAttribute('aria-hidden')).toBe('true')
  })

  it('opens the list of the keys from the menu, with its own key', async () => {
    const { wrapper } = await shell()
    const item = [...document.querySelectorAll<HTMLElement>('.shortcuts')].at(-1)
    expect(item?.getAttribute('role')).toBe('button')
    expect(item?.getAttribute('aria-keyshortcuts')).toBe('?')
    expect(item?.textContent).toContain('Keyboard shortcuts')
    item?.click()
    await flushPromises()
    expect(wrapper.findComponent({ name: 'ShortcutsHelp' }).props('modelValue')).toBe(true)
  })

  // A phone has no keys to list.
  it('lists no keys on a phone', async () => {
    display.xs = true
    await shell()
    expect(document.querySelector('.v-overlay--active .shortcuts')).toBeNull()
  })
})

describe('AppShell shortcuts beyond a vehicle', () => {
  const press = (key: string, code: string) =>
    window.dispatchEvent(new KeyboardEvent('keydown', { key, code, cancelable: true }))

  it('lead back to the first vehicle from the settings', async () => {
    const router = testRouter()
    await router.push('/settings')
    mountWith(AppShell, { router })
    await flushPromises()
    press('1', 'Digit1')
    await vi.waitFor(() =>
      expect(router.currentRoute.value.fullPath).toBe(`/vehicles/${vehicles.items[0]?.id}`),
    )
  })

  it('lead to the vehicle the connection was opened from', async () => {
    const second = vehicles.items[1]?.id
    const router = testRouter()
    await router.push(`/connection?vehicle=${second}`)
    mountWith(AppShell, { router })
    await flushPromises()
    press('3', 'Digit3')
    await vi.waitFor(() =>
      expect(router.currentRoute.value.fullPath).toBe(`/vehicles/${second}/trips`),
    )
  })

  // A vehicle the account does not have (deleted, a link from elsewhere) is not taken.
  it('lead to a vehicle of the account when the connection names another', async () => {
    const router = testRouter()
    await router.push('/connection?vehicle=gone')
    const { wrapper } = mountWith(AppShell, { router })
    await flushPromises()
    expect(wrapper.find('button.vehicle-menu').exists()).toBe(true)
    press('1', 'Digit1')
    await vi.waitFor(() =>
      expect(router.currentRoute.value.path).toMatch(/^\/vehicles\/(?!gone)[^/]+$/),
    )
  })
})
