import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ChargeStatementPage } from '@/pages/charge-statement'
import statement from '@fixtures/charge-statement.json'
import places from '@fixtures/places.json'
import settings from '@fixtures/settings.json'
import vehicles from '@fixtures/vehicles.json'
import { mountWith, testRouter } from '@test/utils'

const { fetchChargeStatement, fetchVehicle, fetchSettings, fetchPlaces, fetchMeterReadings } =
  vi.hoisted(() => ({
    fetchChargeStatement: vi.fn(),
    fetchVehicle: vi.fn(),
    fetchSettings: vi.fn(),
    fetchPlaces: vi.fn(),
    fetchMeterReadings: vi.fn(),
  }))
vi.mock('@/entities/charge', async (original) => ({
  ...(await original<typeof import('@/entities/charge')>()),
  fetchChargeStatement,
}))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  fetchVehicle,
}))
vi.mock('@/entities/settings', async (original) => ({
  ...(await original<typeof import('@/entities/settings')>()),
  fetchSettings,
}))
vi.mock('@/entities/place', async (original) => ({
  ...(await original<typeof import('@/entities/place')>()),
  fetchPlaces,
  fetchMeterReadings,
}))

const place = statement.place.id

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-11-15T12:00:00Z'))
  fetchChargeStatement.mockReset()
  fetchChargeStatement.mockResolvedValue(statement)
  fetchVehicle.mockResolvedValue(vehicles.items[0])
  fetchSettings.mockResolvedValue(settings)
  fetchPlaces.mockResolvedValue(places.items)
  fetchMeterReadings.mockResolvedValue([])
})

async function at(url: string) {
  const router = testRouter()
  await router.push(url)
  const { wrapper } = mountWith(ChargeStatementPage, { router, props: { vehicle: 'v1' } })
  await flushPromises()
  return { wrapper, router }
}

describe('ChargeStatementPage', () => {
  it('reads the place, the period and the price of the URL, leads back to the list, and prints', async () => {
    const { wrapper } = await at(
      `/vehicles/v1/charges/statement?place=${place.toUpperCase()}&period=2026-Q3&price=0,25`,
    )
    expect(fetchChargeStatement).toHaveBeenCalledWith('v1', {
      place,
      from: '2026-07-01T00:00:00.000Z',
      to: '2026-10-01T00:00:00.000Z',
    })
    expect(wrapper.find('.amount').text()).toBe('€7.50')
    expect(wrapper.find('.back').attributes('href')).toBe(`/vehicles/v1/charges?place=${place}`)
    // The readings of the place's meter, folded away, off the paper.
    const meter = wrapper.find('.no-print .meter')
    expect(meter.text()).toContain('Meter readings (optional)')
    await meter.find('.v-expansion-panel-title').trigger('click')
    await flushPromises()
    expect(fetchMeterReadings).toHaveBeenCalledWith(place)
    expect(meter.find('.intro').text()).toContain('(1 Jul 2026) and the end (30 Sept 2026)')
    const print = vi.spyOn(window, 'print').mockImplementation(() => {})
    await wrapper.find('.print').trigger('click')
    expect(print).toHaveBeenCalled()
  })

  it('defaults to the last month over, and asks for a place first', async () => {
    const { wrapper } = await at('/vehicles/v1/charges/statement?place=outside')
    expect(wrapper.find('.choose-place').exists()).toBe(true)
    expect(wrapper.find('.meter').exists()).toBe(false)
    expect(fetchChargeStatement).not.toHaveBeenCalled()
    expect(wrapper.find('.print').attributes('disabled')).toBeDefined()
    expect(wrapper.find('.back').attributes('href')).toBe('/vehicles/v1/charges')
  })

  // A link without a period takes the default one: opened next month, it shows the same.
  it('writes the default period into the URL', async () => {
    const { router } = await at(`/vehicles/v1/charges/statement?place=${place}`)
    await vi.waitFor(() => expect(router.currentRoute.value.query.period).toBe('2026-10'))
  })

  // Never a page of controls alone: printing waits for the statement, and a failure stops it.
  it('prints once the statement is there only', async () => {
    let done: (v: unknown) => void = () => {}
    fetchChargeStatement.mockReturnValue(new Promise((r) => (done = r)))
    const { wrapper } = await at(`/vehicles/v1/charges/statement?place=${place}&period=2026-10`)
    expect(wrapper.find('.print').attributes('disabled')).toBeDefined()
    done(statement)
    await flushPromises()
    expect(wrapper.find('.print').attributes('disabled')).toBeUndefined()
    fetchChargeStatement.mockRejectedValue(new Error('down'))
    const failed = (await at(`/vehicles/v1/charges/statement?place=${place}&period=2026-09`))
      .wrapper
    await vi.waitFor(() => expect(failed.find('.v-alert').exists()).toBe(true))
    expect(failed.find('.print').attributes('disabled')).toBeDefined()
  })

  it('changes the place, the length, the period and the price in the URL', async () => {
    const { wrapper, router } = await at(`/vehicles/v1/charges/statement?place=${place}`)
    // October 2026, the last month over.
    expect(fetchChargeStatement).toHaveBeenLastCalledWith('v1', {
      place,
      from: '2026-10-01T00:00:00.000Z',
      to: '2026-11-01T00:00:00.000Z',
    })
    const buttons = wrapper.findAll('.statement-kind .v-btn')
    expect(buttons.map((b) => b.attributes('aria-pressed'))).toEqual(['true', 'false'])
    await buttons[1]?.trigger('click')
    await vi.waitFor(() => expect(router.currentRoute.value.query.period).toBe('2026-Q4'))
    await flushPromises()
    expect(fetchChargeStatement).toHaveBeenLastCalledWith('v1', {
      place,
      from: '2026-10-01T00:00:00.000Z',
      to: '2027-01-01T00:00:00.000Z',
    })

    await wrapper.find('.statement-price input').setValue('0.2')
    await vi.waitFor(() => expect(router.currentRoute.value.query.price).toBe('0.2'))
    await wrapper.find('.statement-price input').setValue('abc')
    await vi.waitFor(() =>
      expect(wrapper.find('.statement-price').text()).toContain('Enter a price such as 0.25'),
    )
    await wrapper.find('.statement-price input').setValue('')
    await vi.waitFor(() => expect(router.currentRoute.value.query.price).toBeUndefined())
  })
})

it('remembers the three statement options off the printed page', async () => {
  const url = '/vehicles/v1/charges/statement?place=' + place
  const { wrapper } = await at(url)
  const boxes = wrapper.findAll('.no-print .statement-options input')
  expect(boxes).toHaveLength(3)
  for (const box of boxes) await box.setValue(true)
  wrapper.unmount()
  const next = await at(url)
  for (const box of next.wrapper.findAll<HTMLInputElement>('.statement-options input')) {
    expect(box.element.checked).toBe(true)
    await box.setValue(false)
  }
})

it('allows a meter refund but blocks measured-only printing when the readings lookup failed', async () => {
  fetchChargeStatement.mockResolvedValue({
    ...statement,
    readings_unavailable: true,
    energy_unknown: 1,
    energy_kwh: 0,
    charges: statement.charges.map((c) => ({
      ...c,
      energy_kwh: null,
      energy_source: null,
      efficiency: null,
    })),
    meter: {
      start: { id: 'm1', read_at: '2026-09-01T07:00:00Z', index_kwh: 1000 },
      end: { id: 'm2', read_at: '2026-10-01T07:00:00Z', index_kwh: 1052.5 },
      energy_kwh: 52.5,
      gap_kwh: null,
    },
  })
  const { wrapper } = await at('/vehicles/v1/charges/statement?place=' + place + '&price=0.2')
  expect(wrapper.get('.amount').text()).toBe('€10.50')
  const filter = wrapper.get('.statement-options .v-checkbox:last-child input')
  await filter.setValue(true)
  expect(wrapper.get('.print').attributes('disabled')).toBeDefined()
  expect(wrapper.find('.charge-statement').exists()).toBe(false)
  expect(wrapper.get('.v-alert').text()).toContain('could not be loaded')
  await filter.setValue(false)
  expect(wrapper.get('.print').attributes('disabled')).toBeUndefined()
  expect(wrapper.get('.amount').text()).toBe('€10.50')
})
