import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { VehicleSettingsPage } from '@/pages/vehicle-settings'
import { ApiError } from '@/shared/api'
import variants from '@fixtures/variants.json'
import vehicles from '@fixtures/vehicles.json'
import { mountWith, testRouter } from '@test/utils'

const mocks = vi.hoisted(() => ({
  fetchVehicle: vi.fn(),
  fetchVehicles: vi.fn(),
  fetchVariants: vi.fn(),
  setVehiclePicture: vi.fn(),
}))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  ...mocks,
}))

beforeEach(() => {
  Object.values(mocks).forEach((m) => m.mockReset())
  mocks.fetchVehicles.mockResolvedValue(vehicles.items)
  mocks.fetchVariants.mockResolvedValue(variants.items)
})

// The EX30 of the fixtures, the one with variants to choose from.
const ex30 = vehicles.items[2]

async function page(vehicle: string, area: 'model' | 'history' = 'model') {
  const router = testRouter()
  await router.push(`/vehicles/${vehicle}/settings${area === 'history' ? '/history' : ''}`)
  const { wrapper } = mountWith(VehicleSettingsPage, { router, props: { vehicle, area } })
  await flushPromises()
  return wrapper
}

describe('VehicleSettingsPage', () => {
  it("has the vehicle's model form, in the vehicle's shell", async () => {
    mocks.fetchVehicle.mockResolvedValue(ex30)
    const w = await page(ex30?.id ?? '')
    expect(w.find('.v-main h1').text()).toBe('Vehicle settings')
    expect(w.find('.area h2').text()).toBe('Vehicle')
    expect(w.find('.vehicle-model form').exists()).toBe(true)
    // Its alias and sheet after the model; the deletion last, on a tile of its own.
    const tiles = w.findAll('.tiles > *')
    const named = ['vehicle-alias', 'vehicle-capacity', 'vehicle-sheet', 'delete-vehicle']
    expect(tiles.map((t) => t.classes().find((c) => named.includes(c)))).toEqual([
      undefined,
      'vehicle-alias',
      'vehicle-capacity',
      'vehicle-sheet',
      'delete-vehicle',
    ])
    expect(w.find('.vehicle-alias h3').text()).toBe('Alias')
    expect(w.find('.vehicle-sleep').exists()).toBe(false)
    expect(w.find('.vehicle-sheet h3').text()).toBe('Specifications')
    expect(w.find('.import-list').exists()).toBe(false)
    expect(mocks.fetchVariants).toHaveBeenCalledWith(ex30?.id)
    // The vehicle's tabs, none of them this page's.
    expect(w.findAll('.v-tab')).toHaveLength(5)
    expect(w.find('.v-tab[aria-current="page"]').exists()).toBe(false)
  })

  it('adds and removes a picture even when the maker gives no sheet', async () => {
    const vehicle = { ...ex30, sheet: null }
    mocks.fetchVehicle.mockResolvedValue(vehicle)
    const w = await page(ex30?.id ?? '')
    const picker = w.get<HTMLInputElement>('.vehicle-sheet input[type=file]')
    const file = new File(['png'], 'car.png', { type: 'image/png' })
    Object.defineProperty(picker.element, 'files', { value: [file] })
    const pictured = {
      ...vehicle,
      sheet: { ...ex30?.sheet, picture: true, custom_picture: 'first' },
    }
    mocks.fetchVehicle.mockResolvedValue(pictured)
    mocks.setVehiclePicture.mockResolvedValue(pictured)
    await picker.trigger('change')
    await flushPromises()
    expect(mocks.setVehiclePicture).toHaveBeenCalledWith(ex30?.id, file)
    expect(w.get('.vehicle-sheet img').attributes('src')).toContain('/picture?v=first')
    expect(w.get('.vehicle-sheet img').classes()).toContain('custom')
    mocks.fetchVehicle.mockResolvedValue(vehicle)
    mocks.setVehiclePicture.mockResolvedValue(vehicle)
    await w.get('.vehicle-sheet button:nth-of-type(2)').trigger('click')
    await flushPromises()
    expect(mocks.setVehiclePicture).toHaveBeenLastCalledWith(ex30?.id, null)
    expect(w.find('.vehicle-sheet img').exists()).toBe(false)
    expect(w.get('.vehicle-sheet [role=status]').text()).toContain('removed')
  })

  it('keeps the previous picture on an invalid upload', async () => {
    mocks.fetchVehicle.mockResolvedValue({
      ...ex30,
      sheet: { ...ex30?.sheet, picture: true, custom_picture: 'previous' },
    })
    const w = await page(ex30?.id ?? '')
    const picker = w.get<HTMLInputElement>('.vehicle-sheet input[type=file]')
    Object.defineProperty(picker.element, 'files', { value: [new File(['bad'], 'bad.png')] })
    mocks.setVehiclePicture.mockRejectedValue(new ApiError(400, 'invalid_body', ''))
    await picker.trigger('change')
    await flushPromises()
    expect(w.get('.vehicle-sheet [role=alert]').text()).toContain('valid PNG')
    expect(w.get('.vehicle-sheet img').attributes('src')).toContain('/picture?v=previous')
  })

  it.each(['tesla', 'tesla_fleet'] as const)(
    'shows the sleep setting for a Tesla (%s)',
    async (provider) => {
      const tesla = { ...ex30, connection: { ...ex30?.connection, provider } }
      mocks.fetchVehicle.mockResolvedValue(tesla)
      const w = await page(ex30?.id ?? '')
      expect(w.find('.vehicle-sleep h3').text()).toBe('Sleep')
    },
  )

  it.each([
    ['model', 'Vehicle'],
    ['history', 'Import'],
  ] as const)('leads to its areas, %s the one shown', async (area, shown) => {
    mocks.fetchVehicle.mockResolvedValue(ex30)
    const w = await page(ex30?.id ?? '', area)
    const nav = w.find('nav.sub-nav')
    expect(nav.attributes('aria-label')).toBe('Vehicle settings areas')
    const links = nav.findAll('a')
    expect(links.map((a) => [a.text(), a.attributes('href')])).toEqual([
      ['Vehicle', `/vehicles/${ex30?.id}/settings`],
      ['Import', `/vehicles/${ex30?.id}/settings/history`],
    ])
    expect(nav.find('[aria-current="page"]').text()).toBe(shown)
    expect(w.find('.area h2').text()).toBe(shown)
    expect(w.find('.area').attributes('aria-labelledby')).toBe(w.find('.area h2').attributes('id'))
  })

  it('lists what was imported before the ways to import more', async () => {
    mocks.fetchVehicle.mockResolvedValue(ex30)
    const w = await page(ex30?.id ?? '', 'history')
    const tiles = w.findAll('.tiles > section')
    expect(tiles.map((s) => s.classes().includes('import-list'))).toEqual([true, false])
    expect(tiles[1]?.classes()).toContain('import-sources')
    expect(w.find('.vehicle-model').exists()).toBe(false)
    expect(w.find('.delete-vehicle').exists()).toBe(false)
  })

  it.each([
    ['a Volvo', ex30, true],
    ['a Polestar', vehicles.items[4], false],
  ])("offers the Volvo Data Portal's files to %s only, Aximote to both", async (_, v, portal) => {
    mocks.fetchVehicle.mockResolvedValue(v)
    const w = await page(v?.id ?? '', 'history')
    expect(w.find('.aximote-import').exists()).toBe(true)
    expect(w.find('.portal-import').exists()).toBe(portal)
    expect(w.find('.vw-import').exists()).toBe(false)
  })

  it("offers the export of the Volkswagen group's portal to a Škoda", async () => {
    const skoda = { ...ex30, connection: { ...ex30?.connection, provider: 'skoda' } }
    mocks.fetchVehicle.mockResolvedValue(skoda)
    const w = await page(ex30?.id ?? '', 'history')
    expect(w.find('.vw-import').exists()).toBe(true)
    expect(w.find('.portal-import').exists()).toBe(false)
  })

  it.each([
    [new ApiError(404, 'not_found', ''), 'This vehicle does not exist.'],
    [new ApiError(500, 'internal', ''), 'The vehicle could not be loaded. Try again in a moment.'],
  ])('tells a failure: %s', async (e, text) => {
    mocks.fetchVehicle.mockRejectedValue(e)
    const w = await page('nope')
    expect(w.find('.v-main .v-alert').text()).toBe(text)
    expect(w.find('.vehicle-model').exists()).toBe(false)
    expect(w.find('.delete-vehicle').exists()).toBe(false)
  })
})
