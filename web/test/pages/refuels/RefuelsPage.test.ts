import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ChargesPage } from '@/pages/charges'
import { RefuelsPage } from '@/pages/refuels'
import charges from '@fixtures/charges.json'
import refuels from '@fixtures/refuels.json'
import totals from '@fixtures/stats-totals.json'
import vehicle from '@fixtures/vehicle-model.json'
import vehicles from '@fixtures/vehicles.json'
import places from '@fixtures/places.json'
import { mountWith, testRouter } from '@test/utils'

vi.mock('@/widgets/period-chart', () => ({ PeriodChart: { render: () => null } }))
const mocks = vi.hoisted(() => ({
  fetchRefuels: vi.fn(),
  fetchCharges: vi.fn(),
  fetchVehicle: vi.fn(),
  fetchVehicles: vi.fn(),
  fetchStats: vi.fn(),
  fetchPlaces: vi.fn(),
}))
vi.mock('@/entities/refuel', async (original) => ({
  ...(await original<typeof import('@/entities/refuel')>()),
  fetchRefuels: mocks.fetchRefuels,
}))
vi.mock('@/entities/charge', async (original) => ({
  ...(await original<typeof import('@/entities/charge')>()),
  fetchCharges: mocks.fetchCharges,
}))
vi.mock('@/entities/place', async (original) => ({
  ...(await original<typeof import('@/entities/place')>()),
  fetchPlaces: mocks.fetchPlaces,
}))
vi.mock('@/entities/stats', async (original) => ({
  ...(await original<typeof import('@/entities/stats')>()),
  fetchStats: mocks.fetchStats,
}))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  fetchVehicle: mocks.fetchVehicle,
  fetchVehicles: mocks.fetchVehicles,
}))

const hybrid = { ...vehicle, model: { ...vehicle.model, powertrain: 'plugin_hybrid' } }
const id = vehicle.id

beforeEach(() => {
  Object.values(mocks).forEach((m) => m.mockReset())
  mocks.fetchRefuels.mockResolvedValue(refuels)
  mocks.fetchCharges.mockResolvedValue(charges)
  mocks.fetchVehicle.mockResolvedValue(hybrid)
  mocks.fetchVehicles.mockResolvedValue(vehicles.items)
  mocks.fetchStats.mockResolvedValue(totals)
  mocks.fetchPlaces.mockResolvedValue(places.items)
})

async function page(component: typeof RefuelsPage | typeof ChargesPage, path: string) {
  const router = testRouter()
  await router.push(path)
  const { wrapper } = mountWith(component, { router, props: { vehicle: id } })
  await flushPromises()
  return wrapper
}
const switchLinks = (w: Awaited<ReturnType<typeof page>>) =>
  w.findAll('.energy-switch a').map((a) => ({
    text: a.text(),
    href: a.attributes('href'),
    current: a.attributes('aria-current'),
  }))

describe('RefuelsPage', () => {
  it("shows the period's refuels, the charges' tab current", async () => {
    const w = await page(RefuelsPage, `/vehicles/${id}/refuels?to=2026-09-28`)
    expect(w.find('.v-main h1').text()).toBe('Refuels')
    expect(mocks.fetchRefuels).toHaveBeenCalledWith(id, {
      from: undefined,
      to: '2026-09-29T00:00:00.000Z',
      cursor: undefined,
    })
    expect(w.findAll('.refuel-summary')).toHaveLength(2)
    expect(w.find('.v-tab[aria-current="page"]').text()).toBe('Charges')
    expect(w.findAll('.v-tab')).toHaveLength(5)
  })

  it('switches to the charges over the same period', async () => {
    const w = await page(RefuelsPage, `/vehicles/${id}/refuels?to=2026-09-28`)
    expect(w.find('.energy-switch').attributes('aria-label')).toBe('Charges or refuels')
    expect(switchLinks(w)).toEqual([
      { text: 'Charges', href: `/vehicles/${id}/charges?to=2026-09-28`, current: undefined },
      { text: 'Refuels', href: `/vehicles/${id}/refuels?to=2026-09-28`, current: 'page' },
    ])
  })

  it('switches from the charges, without their place', async () => {
    const w = await page(ChargesPage, `/vehicles/${id}/charges?from=2026-09-01&place=outside`)
    expect(switchLinks(w)).toEqual([
      { text: 'Charges', href: `/vehicles/${id}/charges?from=2026-09-01`, current: 'page' },
      { text: 'Refuels', href: `/vehicles/${id}/refuels?from=2026-09-01`, current: undefined },
    ])
  })

  it.each([ChargesPage, RefuelsPage])('offers no switch to an electric car', async (component) => {
    mocks.fetchVehicle.mockResolvedValue(vehicle)
    const w = await page(component, `/vehicles/${id}/charges`)
    expect(w.find('.energy-switch').exists()).toBe(false)
  })
})
