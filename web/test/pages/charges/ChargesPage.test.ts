import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { ChargesPage } from '@/pages/charges'
import charges from '@fixtures/charges.json'
import totals from '@fixtures/stats-totals.json'
import vehicles from '@fixtures/vehicles.json'
import places from '@fixtures/places.json'
import { sessionKeys } from '@/entities/session'
import session from '@fixtures/session.json'
import { mountWith, testQueryClient, testRouter } from '@test/utils'

// The chart has its own tests: here, only that the page loads it, on its period.
vi.mock('@/widgets/period-chart', () => ({
  PeriodChart: defineComponent({
    name: 'PeriodChart',
    props: {
      vehicle: { type: String, required: true },
      kind: { type: String, required: true },
      from: { type: String, default: undefined },
      to: { type: String, default: undefined },
      days: { type: Object, required: true },
      chargeType: { type: String, default: undefined },
      place: { type: String, default: undefined },
    },
    render: () => null,
  }),
}))
const mocks = vi.hoisted(() => ({
  fetchCharges: vi.fn(),
  fetchVehicles: vi.fn(),
  fetchStats: vi.fn(),
  fetchPlaces: vi.fn(),
}))
vi.mock('@/entities/place', async (original) => ({
  ...(await original<typeof import('@/entities/place')>()),
  fetchPlaces: mocks.fetchPlaces,
}))
vi.mock('@/entities/charge', async (original) => ({
  ...(await original<typeof import('@/entities/charge')>()),
  fetchCharges: mocks.fetchCharges,
}))
vi.mock('@/entities/stats', async (original) => ({
  ...(await original<typeof import('@/entities/stats')>()),
  fetchStats: mocks.fetchStats,
}))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  fetchVehicles: mocks.fetchVehicles,
}))

const display = vi.hoisted(() => ({ xs: false }))
vi.mock('vuetify', async (original) => {
  const v = await original<typeof import('vuetify')>()
  const { ref } = await import('vue')
  return { ...v, useDisplay: () => ({ ...v.useDisplay(), xs: ref(display.xs) }) }
})

beforeEach(() => {
  display.xs = false
  Object.values(mocks).forEach((m) => m.mockReset())
  mocks.fetchCharges.mockResolvedValue(charges)
  mocks.fetchVehicles.mockResolvedValue(vehicles.items)
  mocks.fetchStats.mockResolvedValue(totals)
  mocks.fetchPlaces.mockResolvedValue(places.items)
})

const vehicle = vehicles.items[0]?.id ?? ''

describe('ChargesPage', () => {
  it('shows the charges of the period, and leads back to the trips with it', async () => {
    const router = testRouter()
    await router.push(`/vehicles/${vehicle}/charges?to=2026-09-28`)
    const { wrapper } = mountWith(ChargesPage, { router, props: { vehicle } })
    await flushPromises()
    expect(wrapper.find('.v-main h1').text()).toBe('Charges')
    expect(wrapper.findComponent({ name: 'PeriodChart' }).props()).toMatchObject({
      kind: 'charges',
      to: '2026-09-29T00:00:00.000Z',
      days: { to: '2026-09-28' },
    })
    expect(mocks.fetchCharges).toHaveBeenCalledWith(vehicle, {
      from: undefined,
      to: '2026-09-29T00:00:00.000Z',
      cursor: undefined,
    })
    expect(wrapper.findAll('.charge-summary')).toHaveLength(2)
    expect(wrapper.find('.period-totals').text()).toMatch(/^2 charges started in the period/)
    const tabs = wrapper.findAll('.v-tab')
    expect(tabs.map((t) => t.attributes('href'))).toEqual([
      `/vehicles/${vehicle}`,
      `/vehicles/${vehicle}/health`,
      `/vehicles/${vehicle}/trips?to=2026-09-28`,
      `/vehicles/${vehicle}/charges?to=2026-09-28`,
      `/vehicles/${vehicle}/stats?to=2026-09-28`,
    ])
    expect(wrapper.find('.v-tab[aria-current="page"]').text()).toBe('Charges')
    expect(wrapper.find('a.csv-download').attributes('href')).toBe(
      `api/v1/vehicles/${vehicle}/charges.csv?to=2026-09-29T00%3A00%3A00.000Z`,
    )
  })

  it('narrows the list, its totals, its chart and its file to the place of the URL', async () => {
    const router = testRouter()
    await router.push(`/vehicles/${vehicle}/charges?to=2026-09-28&place=outside`)
    const { wrapper } = mountWith(ChargesPage, { router, props: { vehicle } })
    await flushPromises()
    expect(wrapper.find('.place-select').text()).toContain('Elsewhere')
    expect(mocks.fetchCharges).toHaveBeenCalledWith(vehicle, {
      from: undefined,
      to: '2026-09-29T00:00:00.000Z',
      cursor: undefined,
      place: 'outside',
    })
    expect(mocks.fetchStats).toHaveBeenCalledWith(
      vehicle,
      expect.objectContaining({ to: '2026-09-29T00:00:00.000Z', place: 'outside' }),
    )
    expect(wrapper.findComponent({ name: 'PeriodChart' }).props('place')).toBe('outside')
    expect(wrapper.find('a.csv-download').attributes('href')).toBe(
      `api/v1/vehicles/${vehicle}/charges.csv?to=2026-09-29T00%3A00%3A00.000Z&place=outside`,
    )
    // The tabs keep the place for the charges only.
    const tabs = wrapper.findAll('.v-tab').map((t) => t.attributes('href'))
    expect(tabs[2]).toBe(`/vehicles/${vehicle}/trips?to=2026-09-28`)
    expect(tabs[3]).toBe(`/vehicles/${vehicle}/charges?to=2026-09-28&place=outside`)
    // A statement is of a place: outside every place, it asks for one.
    expect(wrapper.find('.charge-statement-link').attributes('href')).toBe(
      `/vehicles/${vehicle}/charges/statement`,
    )
  })

  it('keeps the charging type with the place, including when switching types', async () => {
    const router = testRouter()
    await router.push(`/vehicles/${vehicle}/charges?place=elsewhere&type=DC`)
    const { wrapper } = mountWith(ChargesPage, { router, props: { vehicle } })
    await flushPromises()
    expect(wrapper.find('.charge-type-select').text()).toContain('DC')
    expect(wrapper.find('.place-select').text()).toContain('Elsewhere or no position')
    expect(wrapper.find('.charge-statement-link').attributes('href')).not.toContain('place=')
    expect(wrapper.find('a.csv-download').attributes('href')).toContain('?place=elsewhere&type=DC')
    expect(wrapper.find('a.charge-summary').attributes('href')).toContain(
      '?place=elsewhere&type=DC',
    )
    expect(wrapper.findComponent({ name: 'PeriodChart' }).props('chargeType')).toBe('DC')
    const select = wrapper
      .findAllComponents({ name: 'VSelect' })
      .find((v) => v.classes().includes('charge-type-select'))
    select?.vm.$emit('update:modelValue', 'AC')
    await vi.waitFor(() =>
      expect(router.currentRoute.value.query).toEqual({ place: 'elsewhere', type: 'AC' }),
    )
    await flushPromises()
    for (const fetch of [mocks.fetchCharges, mocks.fetchStats]) {
      expect(fetch).toHaveBeenLastCalledWith(
        vehicle,
        expect.objectContaining({ place: 'elsewhere', type: 'AC' }),
      )
    }
    select?.vm.$emit('update:modelValue', 'any')
    await vi.waitFor(() => expect(router.currentRoute.value.query).toEqual({ place: 'elsewhere' }))
  })

  it('leads to the statement of the place of the URL', async () => {
    const router = testRouter()
    const place = '5e1f0000-0000-4000-8000-000000000001'
    await router.push(`/vehicles/${vehicle}/charges?place=${place}`)
    const { wrapper } = mountWith(ChargesPage, { router, props: { vehicle } })
    await flushPromises()
    expect(wrapper.find('.charge-statement-link').attributes('href')).toBe(
      `/vehicles/${vehicle}/charges/statement?place=${place}`,
    )
  })

  it('offers no CSV file to an account whose offer leaves it out', async () => {
    const router = testRouter()
    await router.push(`/vehicles/${vehicle}/charges`)
    const queryClient = testQueryClient()
    queryClient.setQueryData(sessionKeys.current(), {
      ...session,
      limits: { history_from: null, unavailable: ['csv'], unread_vehicles: [] },
    })
    const { wrapper } = mountWith(ChargesPage, { router, queryClient, props: { vehicle } })
    await flushPromises()
    expect(wrapper.findAll('.charge-summary')).toHaveLength(2)
    expect(wrapper.find('.csv-download').exists()).toBe(false)
    expect(wrapper.find('.readings-download').exists()).toBe(false)
  })
  it('keeps charge filters and the readings limit in the phone menu', async () => {
    display.xs = true
    const router = testRouter()
    await router.push(`/vehicles/${vehicle}/charges?place=elsewhere&type=DC`)
    const { wrapper } = mountWith(ChargesPage, { router, props: { vehicle } })
    await flushPromises()
    await wrapper.get('button.export-menu').trigger('click')
    await flushPromises()
    const menu = document.querySelector('.export-list')
    expect(menu?.querySelector('a.charge-statement-link')?.getAttribute('href')).toBe(
      `/vehicles/${vehicle}/charges/statement`,
    )
    expect(menu?.querySelector('a.csv-download[download]')?.getAttribute('href')).toContain(
      'place=elsewhere&type=DC',
    )
    expect(menu?.querySelector('a.readings-download')).toBeNull()
    expect(menu?.textContent).toContain('choose 31 days at most')
    wrapper.unmount()
  })
})
