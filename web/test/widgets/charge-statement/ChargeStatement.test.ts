import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/shared/api'
import { ChargeStatement } from '@/widgets/charge-statement'
import statement from '@fixtures/charge-statement.json'
import settings from '@fixtures/settings.json'
import unset from '@fixtures/settings-unset.json'
import vehicles from '@fixtures/vehicles.json'
import { mountWith, seen } from '@test/utils'

const { fetchChargeStatement, fetchVehicle, fetchSettings } = vi.hoisted(() => ({
  fetchChargeStatement: vi.fn(),
  fetchVehicle: vi.fn(),
  fetchSettings: vi.fn(),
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

const car = vehicles.items[0]
const place = statement.place.id
const september = { kind: 'month', year: 2026, index: 9 } as const
const charge = statement.charges[0]
// Two more: the maker's record, and one whose energy is unknown.
const full = {
  ...statement,
  charges: [
    charge,
    {
      ...charge,
      id: 'b',
      energy_kwh: 19.46,
      energy_source: 'maker',
      efficiency: null,
    },
    { ...charge, id: 'c', type: null, energy_kwh: null, energy_source: null, efficiency: null },
  ],
  energy_kwh: 49.46,
  energy_unknown: 1,
}

beforeEach(() => {
  fetchChargeStatement.mockReset()
  fetchVehicle.mockResolvedValue(car)
  fetchSettings.mockResolvedValue(settings)
})

const plain = (s = '') => s.replace(/\s+/g, ' ').trim()

async function mounted(props: Record<string, unknown> = {}) {
  const { wrapper } = mountWith(ChargeStatement, {
    props: { vehicle: car?.id, place, period: september, ...props },
  })
  await flushPromises()
  return wrapper
}

describe('ChargeStatement', () => {
  it("lists the place's charges of the period with their energy, the total and the refund", async () => {
    fetchChargeStatement.mockResolvedValue(full)
    const w = await mounted({ price: 0.2534, showSource: true, showDetails: true })
    expect(fetchChargeStatement).toHaveBeenCalledWith(car?.id, {
      place,
      from: '2026-09-01T00:00:00.000Z',
      to: '2026-10-01T00:00:00.000Z',
    })
    expect(w.find('h1').text()).toBe('Statement of charges')
    expect(w.text()).toContain('Maison de Tante Agathe')
    expect(plain(w.find('.period').text())).toBe('September 2026 (1 – 30 Sept 2026)')
    expect(w.find('.vehicle').text()).toContain(car?.vin)
    const rows = w
      .findAll('tbody tr')
      .map((r) => r.findAll('td').map((c) => plain(seen(c.element))))
    expect(rows.map((r) => r.slice(3))).toEqual([
      ['30 kWh', 'Estimated, 88% efficiency'],
      ['19.46 kWh', "Maker's record"],
      ['Unknown', 'Unknown'],
    ])
    expect(rows[0]?.slice(0, 3)).toEqual(['28 Sept 2026', '18:20–18:30', '21:56'])
    expect(w.find('tfoot th').text()).toBe('3 charges')
    expect(plain(w.find('.total').text())).toBe('49.46 kWh')
    expect(plain(w.find('.price').text())).toBe('€0.2534/kWh')
    expect(plain(w.find('.amount').text())).toBe('€12.53')
    expect(w.find('.note').text()).toContain('does not verify meter certification')
    expect(w.find('.estimate').exists()).toBe(true)
    expect(w.find('.unknown').text()).toBe(
      '1 charge has no known energy: it is left out of the total.',
    )
    expect(w.find('.issued').text()).toMatch(/^Made with Runsten on /)
  })

  it('dates a charge first seen after midnight by that day, its start told with its date', async () => {
    const night = {
      ...charge,
      start: { after: '2026-09-28T21:30:00Z', before: '2026-09-29T00:10:00Z' },
      end: { after: '2026-09-29T02:00:00Z', before: '2026-09-29T02:05:00Z' },
    }
    fetchChargeStatement.mockResolvedValue({ ...statement, charges: [night] })
    const w = await mounted()
    const cells = w.findAll('tbody td').map((c) => plain(seen(c.element)))
    expect(cells[0]).toBe('29 Sept 2026')
    expect(cells[1]).toContain('28 Sept 2026')
  })

  // A history limit moves the API's from: the paper tells the day the charges start.
  it("prints the day the account's history starts, when within the period", async () => {
    fetchChargeStatement.mockResolvedValue({ ...full, from: '2026-09-15T00:00:00Z' })
    const w = await mounted()
    expect(plain(w.find('.since').text())).toBe(
      "Only the charges from 15 Sept 2026: the account's history starts on that day.",
    )
    fetchChargeStatement.mockResolvedValue({ ...full, from: '2026-09-01T00:00:00Z' })
    expect((await mounted()).find('.since').exists()).toBe(false)
  })

  it('identifies the charger separately from the maker and the period meter', async () => {
    fetchChargeStatement.mockResolvedValue({
      ...full,
      charges: [{ ...charge, energy_source: 'charger', efficiency: null }],
    })
    const w = await mounted({ showSource: true })
    expect(w.find('tbody').text()).toContain('Charger reading')
    expect(w.find('.estimate').exists()).toBe(false)
  })

  it('asks for the price, and the currency before the amount', async () => {
    fetchChargeStatement.mockResolvedValue({
      ...full,
      charges: [full.charges[1]],
      energy_kwh: 19.46,
      energy_unknown: 0,
    })
    let w = await mounted()
    expect(w.find('.price').text()).toBe('Not entered')
    expect(w.find('.amount').text()).toBe('Unknown')
    expect(w.find('.estimate').exists()).toBe(false)
    expect(w.find('.unknown').exists()).toBe(false)

    fetchSettings.mockResolvedValue(unset)
    w = await mounted({ price: 0.25 })
    expect(w.find('.amount a').text()).toBe("Choose the account's currency in the settings")
    expect(w.find('.amount a').attributes('href')).toBe('/settings')
  })

  it("refunds on the meter's energy when its readings span the period, with the gap", async () => {
    const meter = {
      start: { id: 'm1', read_at: '2026-09-01T07:00:00Z', index_kwh: 1000 },
      end: { id: 'm2', read_at: '2026-10-01T07:00:00Z', index_kwh: 1052.5 },
      energy_kwh: 52.5,
      gap_kwh: 3.04,
    }
    fetchChargeStatement.mockResolvedValue({ ...full, meter })
    const w = await mounted({ price: 0.2 })
    expect(plain(w.find('.meter-span').text())).toBe(
      'Meter: index 1,000 kWh on 1 Sept 2026 07:00, 1,052.5 kWh on 1 Oct 2026 07:00.',
    )
    expect(plain(w.find('.meter-energy').text())).toBe('52.5 kWh')
    expect(plain(w.find('.charges-energy').text())).toBe('49.46 kWh')
    expect(plain(w.find('.gap').text())).toBe('+3.04 kWh')
    expect(plain(w.find('.amount').text())).toBe('€10.50')
    expect(w.find('.note.meter').text()).toContain('as entered by the user')

    // A meter that went back: its energy is not stated, the charges' total is refunded.
    fetchChargeStatement.mockResolvedValue({
      ...full,
      meter: { ...meter, energy_kwh: null, gap_kwh: null },
    })
    const back = await mounted({ price: 0.2 })
    expect(back.find('.meter-energy').text()).toBe('Unknown')
    expect(back.find('.gap').exists()).toBe(false)
    expect(plain(back.find('.amount').text())).toBe('€9.89')
    expect(back.find('.meter-backwards').exists()).toBe(true)

    // A meter with no charge in the period still gives a refund.
    fetchChargeStatement.mockResolvedValue({
      ...statement,
      charges: [],
      energy_kwh: 0,
      meter: { ...meter, gap_kwh: 52.5 },
    })
    const empty = await mounted({ price: 0.2 })
    expect(plain(empty.find('.amount').text())).toBe('€10.50')
  })

  it('names a quarter, and tells an empty period and a failure', async () => {
    fetchChargeStatement.mockResolvedValue({ ...statement, charges: [], energy_kwh: 0 })
    const w = await mounted({ period: { kind: 'quarter', year: 2026, index: 4 } })
    expect(fetchChargeStatement).toHaveBeenCalledWith(car?.id, {
      place,
      from: '2026-10-01T00:00:00.000Z',
      to: '2027-01-01T00:00:00.000Z',
    })
    expect(plain(w.find('.period').text())).toBe('Q4 2026 (1 Oct – 31 Dec 2026)')
    expect(w.find('.empty').text()).toBe('No charge at this place in this period.')
    expect(w.find('table').exists()).toBe(false)
    expect(w.find('.refund').exists()).toBe(false)

    fetchChargeStatement.mockRejectedValue(new ApiError(404, 'not_found', 'no such place'))
    const failed = await mounted({ place: '00000000-0000-4000-8000-000000000000' })
    expect(failed.find('.v-alert').text()).toBe(
      'The statement could not be loaded. Try again in a moment.',
    )
  })
})

it('keeps the short estimate notice and controls source and efficiency independently', async () => {
  fetchChargeStatement.mockResolvedValue(full)
  const compact = await mounted()
  expect(compact.findAll('thead th')).toHaveLength(4)
  expect(compact.get('.estimate').text()).toContain('Some energy values are estimates')
  expect(compact.text()).not.toContain('88%')
  expect(compact.text()).toContain('does not verify meter certification')
  const sources = await mounted({ showSource: true })
  expect(sources.findAll('thead th')).toHaveLength(5)
  expect(sources.get('tbody').text()).toContain('Estimated')
  expect(sources.text()).not.toContain('88%')
  const details = await mounted({ showDetails: true })
  expect(details.findAll('thead th')).toHaveLength(4)
  expect(plain(details.get('tbody').text())).toContain('88% efficiency')
})

it('refunds only measured rows regardless of the period meter and skips unknowns', async () => {
  fetchChargeStatement.mockResolvedValue({
    ...full,
    charges: [
      ...full.charges,
      { ...charge, id: 'd', energy_kwh: 1.04, energy_source: 'charger', efficiency: null },
    ],
    meter: { energy_kwh: 60 },
  })
  const w = await mounted({ measuredOnly: true, price: 0.25 })
  expect(w.findAll('tbody tr')).toHaveLength(2)
  expect(plain(w.get('.total').text())).toBe('20.5 kWh')
  expect(plain(w.get('.amount').text())).toBe('€5.13')
  expect(w.find('.meter-span,.estimate,.unknown').exists()).toBe(false)
  expect(w.text()).toContain('does not verify meter certification')
  expect(w.get('.measured').text()).toContain('period meter is not used')
  fetchChargeStatement.mockResolvedValue(statement)
  const empty = await mounted({ measuredOnly: true, price: 0.25 })
  expect(empty.get('.empty').text()).toContain('No measured charges')
  expect(empty.find('.refund').exists()).toBe(false)
})
