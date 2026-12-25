import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { chargeKeys } from '@/entities/charge'
import { ApiError } from '@/shared/api'
import { ChargeDetails } from '@/widgets/charge-details'
import battery from '@fixtures/battery.json'
import rated from '@fixtures/battery-rated.json'
import entered from '@fixtures/charge-cost.json'
import imported from '@fixtures/charge-imported.json'
import charge from '@fixtures/charge.json'
import charges from '@fixtures/charges.json'
import settings from '@fixtures/settings.json'
import unset from '@fixtures/settings-unset.json'
import { sessionKeys } from '@/entities/session'
import { i18n } from '@/shared/i18n'
import session from '@fixtures/session.json'
import { heard, mountWith, seen, testQueryClient } from '@test/utils'

// The public build's: no page lifts the limits.
vi.mock('@/entities/session/extensions', () => ({ limitsPage: null }))

const { fetchCharge, fetchSettings, getBattery } = vi.hoisted(() => ({
  getBattery: vi.fn(),
  fetchCharge: vi.fn(),
  fetchSettings: vi.fn(),
}))
vi.mock('@/entities/battery', async (original) => ({
  ...(await original<typeof import('@/entities/battery')>()),
  getBattery,
}))
vi.mock('@/entities/charge', async (original) => ({
  ...(await original<typeof import('@/entities/charge')>()),
  fetchCharge,
}))
vi.mock('@/entities/settings', async (original) => ({
  ...(await original<typeof import('@/entities/settings')>()),
  fetchSettings,
}))

beforeEach(() => {
  getBattery.mockReset().mockResolvedValue(battery)
  fetchCharge.mockReset()
  fetchSettings.mockReset()
  fetchSettings.mockResolvedValue(settings)
})

const plain = (s: string) => s.replace(/\s+/g, ' ').trim()

async function mounted(body: unknown, unavailable: string[] = []) {
  if (body instanceof Error) fetchCharge.mockRejectedValue(body)
  else fetchCharge.mockResolvedValue(body)
  const queryClient = testQueryClient()
  queryClient.setQueryData(sessionKeys.current(), {
    ...session,
    limits: unavailable.length ? { history_from: null, unavailable, unread_vehicles: [] } : null,
  })
  const { wrapper } = mountWith(ChargeDetails, { queryClient, props: { vehicle: 'v1', id: 'x' } })
  await flushPromises()
  return wrapper
}

type Wrapper = Awaited<ReturnType<typeof mounted>>

function facts(w: Wrapper, card: string) {
  return Object.fromEntries(
    w.findAll(`.${card} .fact`).map((f) => [f.find('dt').text(), seen(f.find('.value').element)]),
  )
}

const costNotes = (w: Wrapper) => w.findAll('.cost-note').map((n) => plain(n.text()))

describe('ChargeDetails', () => {
  it('explains the retained span gap and its limit for this charge only', async () => {
    const w = await mounted({
      ...charge,
      id: battery.exclusions.find((x) => x.reason === 'power_gap')?.charge,
    })
    const text = plain(w.get('.charge-capacity').text())
    expect(text).not.toContain('Largest gap')
    expect(w.get('.capacity-hint').text()).toContain('Not used')
    expect(w.getComponent({ name: 'VTooltip' }).props('text')).toContain(
      'Largest gap between power readings (5 min, maximum 3 min)',
    )
    expect(text).not.toContain('Charging too slowly')
  })
  it('omits the capacity section for a short charge alone', async () => {
    const w = await mounted({
      ...charge,
      id: battery.exclusions.find((x) => x.reason === 'span_soc')?.charge,
    })
    expect(w.find('.charge-capacity').exists()).toBe(false)
  })
  it('distinguishes a retained power estimate from an excluded rated one', async () => {
    getBattery.mockResolvedValue(rated)
    const w = await mounted({ ...charge, id: rated.exclusions[0]?.charge })
    const text = plain(w.get('.charge-capacity').text())
    expect(plain(w.get('.charge-capacity h3').text())).toContain('72 kWh')
    expect(w.find('.charge-capacity dd .figure').exists()).toBe(false)
    expect(w.get('.charge-capacity dd p').text()).toBe('Retained in the history only')
    expect(text).toContain('Rated range')
    expect(text).toContain('45%, minimum 50%')
  })
  it('marks both current estimates of one charge', async () => {
    const w = await mounted({ ...charge, id: battery.estimates.at(-1)?.charge })
    expect(w.find('.charge-capacity h3 .figure').exists()).toBe(false)
    expect(w.findAll('.charge-capacity dd .figure')).toHaveLength(2)
    expect(
      w
        .get('.charge-capacity')
        .text()
        .match(/Used in the current estimate/g),
    ).toHaveLength(2)
  })
  it('does not count an import without candidates as excluded', async () => {
    const w = await mounted(imported)
    expect(w.get('.charge-capacity').text()).toContain('No estimate applies')
  })
  it('distinguishes an older battery response from a charge without candidates', async () => {
    getBattery.mockResolvedValue({ ...battery, exclusions: undefined })
    const w = await mounted(charge)
    expect(w.get('h1').text()).toBe('Charge')
    expect(w.get('.charge-capacity').text()).toContain('could not be loaded')
  })

  it('keeps the charge visible if the battery cannot be read', async () => {
    getBattery.mockRejectedValue(new Error('offline'))
    const w = await mounted(charge)
    expect(w.get('h1').text()).toBe('Charge')
    expect(w.get('.charge-capacity').text()).toContain('could not be loaded')
  })

  it('shows the bounds, the duration, the type, the target and the current', async () => {
    const w = await mounted(charge)
    expect(w.find('h1').text()).toBe('Charge')
    expect(facts(w, 'when')).toEqual({
      Start: '18:20–18:30',
      End: '21:56',
      Duration: '3 hrs, 25 mins – 3 hrs, 36 mins',
    })
    expect(facts(w, 'figures')).toEqual({
      Type: 'AC',
      'State of charge': '47% → 80%',
      Target: '80%',
      'Highest current': '16 A',
      Phases: '3',
    })
    expect(facts(w, 'position')).toEqual({ Coordinates: '45.76400, 4.83570' })
    expect(w.find('.position a').attributes('href')).toContain('openstreetmap.org')
  })

  it('dates a charge first seen after midnight by that day', async () => {
    // Plugged in out of reach in the evening, first seen charging after midnight.
    const w = await mounted({
      ...charge,
      start: { after: '2026-09-28T21:30:00Z', before: '2026-09-29T00:10:00Z' },
      end: { after: '2026-09-29T02:00:00Z', before: '2026-09-29T02:05:00Z' },
    })
    expect(w.find('header').text()).toContain('Tuesday, 29 September 2026')
    expect(facts(w, 'when').Start).toContain('28 Sept 2026')
  })

  it('says no current for a car that tells none', async () => {
    const w = await mounted({ ...charge, max_current_a: null, phases: null })
    expect(Object.keys(facts(w, 'figures'))).toEqual(['Type', 'State of charge', 'Target'])
  })

  it('gives the address of the position, where the geocoder found one', async () => {
    const w = await mounted({ ...charge, place: null, address: 'Rue de la République, Lyon' })
    expect(facts(w, 'position')).toEqual({
      Address: 'Rue de la République, Lyon',
      Coordinates: '45.76400, 4.83570',
    })
  })

  it('shows both energy estimates, and says they are estimates', async () => {
    const w = await mounted(charge)
    expect(facts(w, 'energies')).toEqual({
      'Energy (from state of charge)': '26.4 kWh',
      'Energy (from charging power)': '25.3 kWh',
    })
    expect(w.find('.energies .note').text()).toBe(
      'Two separate estimates, neither a measurement: the vehicle has no energy meter to read.',
    )
  })

  it('puts the energy the vehicle measured first, and says the cost rests on it', async () => {
    const w = await mounted({ ...charge, energy_measured_kwh: 24.8 })
    expect(facts(w, 'energies')).toEqual({
      'Energy (measured by the vehicle)': '24.8 kWh',
      'Energy (from state of charge)': '26.4 kWh',
      'Energy (from charging power)': '25.3 kWh',
    })
    expect(Object.keys(facts(w, 'energies'))[0]).toBe('Energy (measured by the vehicle)')
    expect(w.find('.energies .note').text()).toBe(
      'Runsten uses the energy measured by the vehicle to estimate the charging cost from your tariff. The other figures are estimates for comparison.',
    )
  })

  it('puts the energy the maker recorded from the grid first, with the losses', async () => {
    const w = await mounted({
      ...charge,
      energy_grid_kwh: 30,
      energy: {
        ...charge.energy,
        charger: { kwh: 30, source: 'manufacturer', estimated: false },
        losses: { kwh: 3.6, pct: 12, estimated: true },
      },
      cost: { ...charge.cost, energy_kwh: 30, efficiency: null },
    })
    expect(facts(w, 'energies')).toEqual({
      'Energy at the charger (recorded by the maker)': '30 kWh',
      // 30 − 26.4, the estimate from the state of charge.
      'Estimated charging losses': '3.6 kWh',
      'Energy (from state of charge)': '26.4 kWh',
      'Energy (from charging power)': '25.3 kWh',
    })
    expect(w.findAll('.balance .track')).toHaveLength(1)
    expect(plain(w.get('.balance .legend > div:last-child strong').text())).toBe('3.6 kWh')
    expect(w.get('.losses-basis').element.closest('.fact')?.querySelector('dt')?.textContent).toBe(
      'Energy (from state of charge)',
    )
    expect(plain(w.find('.losses-share').text())).toBe('12% of the energy at the charger')
    expect(w.find('.energies .note').text()).toBe(
      'The maker recorded the energy at the charger, including losses. Runsten uses it for tariff estimates and shows losses only when both figures cover the same charge.',
    )
    expect(costNotes(w)).toEqual([
      'Estimated from the tariff of Maison de Tante Agathe',
      '30 kWh billed, as recorded by the maker',
      'The exact time of the charge is not known: its cost lies within this range.',
    ])
  })

  it('bills the selected charger total without crediting it to the maker', async () => {
    const w = await mounted({
      ...charge,
      energy_grid_kwh: 30,
      energy: {
        ...charge.energy,
        measurement_reason: 'matched',
        charger: { kwh: 28, source: 'external', estimated: false },
      },
      cost: { ...charge.cost, energy_kwh: 28, efficiency: null },
    })
    expect(facts(w, 'energies')['Energy at the charger (external measurement)']).toBe('28 kWh')
    expect(w.find('.energies .note').text()).toContain('used for tariff estimates')
    expect(costNotes(w)).toContain('28 kWh billed')
  })

  it('uses the server balance even when raw estimates differ', async () => {
    const w = await mounted({
      ...charge,
      energy_measured_kwh: 24,
      energy_grid_kwh: 30,
      energy: {
        battery: { kwh: 24, source: 'counter', estimated: false },
        charger: { kwh: 30, source: 'manufacturer', estimated: false },
        losses: { kwh: 6, pct: 20, estimated: false },
      },
    })
    expect(facts(w, 'energies')['Charging losses']).toBe('6 kWh')
    expect(plain(w.find('.losses-share').text())).toBe('20% of the energy at the charger')
  })

  it('keeps the maker total without inventing losses on older servers or mismatched windows', async () => {
    for (const energy of [
      undefined,
      { ...charge.energy, charger: { kwh: 30, source: 'manufacturer', estimated: false } },
    ]) {
      const w = await mounted({ ...charge, energy, energy_grid_kwh: 30 })
      expect(facts(w, 'energies')['Energy at the charger (recorded by the maker)']).toBe('30 kWh')
      expect(w.find('.balance .track').exists()).toBe(false)
      expect(w.find('.losses-share').exists()).toBe(false)
    }
  })

  it('tells a reconstructed charge, both energies still shown', async () => {
    const w = await mounted(charges.items[1])
    expect(w.find('.reconstructed-note .event-when').text()).toBe(
      'Happened between 01:00 and 04:00',
    )
    expect(w.find('.when').exists()).toBe(false)
    expect(facts(w, 'energies')).toEqual({
      'Energy (from state of charge)': '17.6 kWh',
      'Energy (from charging power)': 'Unknown',
    })
    expect(facts(w, 'figures')).toEqual({
      Type: 'Unknown',
      'State of charge': '40% → 62%',
      Target: 'Unknown',
    })
    expect(w.find('.position a').exists()).toBe(false)
  })

  it('tells an imported charge: its average power, the energy and the cost the app gave', async () => {
    const w = await mounted(imported)
    expect(w.find('.imported-note .imported').text()).toBe('Imported from Aximote')
    expect(facts(w, 'when')).toEqual({ Start: '19:10', End: '21:40', Duration: '2 hrs, 30 mins' })
    expect(facts(w, 'energies')).toEqual({
      'Energy (from state of charge)': '12.8 kWh',
      'Energy (from charging power)': '10.6 kWh',
      'Average power': '4.2 kW',
    })
    expect(w.find('.energies .note').text()).toContain('is the one the source gave')
    expect(costNotes(w)).toEqual(['As the app it was imported from gave it'])
    // Its cost is the app's, or its tariff's: none to enter.
    expect(w.find('.charge-cost-editor').exists()).toBe(false)
    expect(w.findAll('button').filter((b) => b.text().includes('Enter the cost'))).toHaveLength(0)
  })

  it('tells an unknown charge', async () => {
    const w = await mounted(new ApiError(404, 'not_found', ''))
    expect(w.find('.v-alert').text()).toBe('This charge does not exist.')
  })

  it('tells another failure', async () => {
    const w = await mounted(new ApiError(0, 'network', ''))
    expect(w.find('.v-alert').text()).toBe('The charge could not be loaded. Try again in a moment.')
  })

  // Each card is a section of the page, under its <h1>.
  it('titles its cards with headings', async () => {
    const w = await mounted(charge)
    expect(w.findAll('.v-card-title').map((h) => [h.element.tagName, h.text()])).toEqual([
      ['H2', 'Energy'],
      ['H2', 'Cost'],
      ['H2', 'When'],
      ['H2', 'Figures'],
      ['H2', 'Position'],
    ])
  })

  it("estimates a cost from its place's tariff: a range, read as words, and why", async () => {
    const w = await mounted(charge)
    expect(facts(w, 'cost')).toEqual({ Place: 'Maison de Tante Agathe', Cost: '€5.24 – €5.79' })
    expect(heard(w.findAll('.cost .fact .value')[1]?.element ?? document.body)).toBe(
      'from €5.24 to €5.79',
    )
    expect(costNotes(w)).toEqual([
      'Estimated from the tariff of Maison de Tante Agathe',
      '30 kWh billed (estimated), assuming an efficiency of 88%',
      'The exact time of the charge is not known: its cost lies within this range.',
    ])
    const link = w.find('.cost .place-link')
    expect(link.text()).toBe('Open the place and its tariff')
    // In the theme's color, not the browser's blue.
    expect(link.classes()).toContain('text-primary')
    expect(link.attributes('href')).toBe('/settings/places/5e1f0000-0000-4000-8000-000000000001')
    expect(w.find('.create-place').exists()).toBe(false)
    expect(w.find('.charge-cost-editor .toggle').text()).toBe('Enter the cost')
    expect(w.find('.delete-cost').exists()).toBe(false)
  })

  it('shows an entered cost, its energy and its note, to change or delete', async () => {
    const w = await mounted(entered)
    expect(facts(w, 'cost')).toEqual({ Place: 'Outside any place', Cost: '€8.50' })
    expect(costNotes(w)).toEqual([
      'Entered',
      '20.1 kWh billed',
      'Note: Borne du parking, carte Chargemap',
    ])
    expect(w.find('.charge-cost-editor .toggle').text()).toBe('Change the entered cost')
    expect(w.find('.delete-cost').text()).toBe('Delete the entered cost')
    // Without a position, no place can be made from it.
    expect(w.find('.create-place').exists()).toBe(false)
  })

  it('says an entered 0 is free, and an entered cost without energy nor note', async () => {
    const w = await mounted({
      ...entered,
      cost: { ...entered.cost, min_minor: 0, max_minor: 0, energy_kwh: null, note: null },
    })
    expect(facts(w, 'cost').Cost).toBe('Free')
    expect(costNotes(w)).toEqual(['Entered'])
  })

  it('says a place set by hand, and offers to change it or give it back to the position', async () => {
    const w = await mounted({ ...charge, place_origin: 'hand' })
    expect(facts(w, 'cost').Place).toBe(charge.place?.name)
    expect(w.find('.place-by-hand').text()).toBe('Set by hand')
    expect(w.find('.charge-place-editor .toggle').text()).toBe('Change the place')
    expect(w.find('.remove-place').text()).toBe('Remove the chosen place')
  })

  it('offers to change the place found from the position', async () => {
    const w = await mounted(charge)
    expect(w.find('.place-by-hand').exists()).toBe(false)
    expect(w.find('.charge-place-editor .toggle').exists()).toBe(true)
    expect(w.find('.remove-place').exists()).toBe(false)
  })

  it('offers to create a place at the position of a charge outside any', async () => {
    const w = await mounted({ ...charge, place: null, cost: null })
    expect(facts(w, 'cost')).toEqual({ Place: 'Outside any place', Cost: 'Unknown' })
    expect(costNotes(w)).toEqual(['Neither a tariff nor an entered cost gives it.'])
    const create = w.find('.create-place')
    expect(create.text()).toBe('Create a place here')
    expect(create.attributes('href')).toBe('/settings/places/new?lat=45.76400&lon=4.83570')
  })

  it('tells a charge at a place that its tariff gives no price, and leads to it', async () => {
    const w = await mounted({ ...charge, cost: null })
    expect(facts(w, 'cost')).toEqual({ Place: charge.place?.name, Cost: 'Unknown' })
    expect(costNotes(w)).toEqual([`No price at ${charge.place?.name} covers this charge.`])
    expect(w.find('.charge-cost-editor').exists()).toBe(true)
  })

  it('does not blame the tariff of a charge whose energy is unknown', async () => {
    const w = await mounted({ ...charge, energy_soc_kwh: null, cost: null })
    expect(costNotes(w)).toEqual(['Neither a tariff nor an entered cost gives it.'])
  })

  it('blames the tariff of a charge whose energy the vehicle measured alone', async () => {
    const w = await mounted({
      ...charge,
      energy_soc_kwh: null,
      energy_measured_kwh: 24.8,
      cost: null,
    })
    expect(costNotes(w)[0]).toMatch(/^No price at .+ covers this charge/)
  })

  it('tells an unknown cost without a place nor a position', async () => {
    const w = await mounted(charges.items[1])
    expect(facts(w, 'cost')).toEqual({ Place: 'Outside any place', Cost: 'Unknown' })
    expect(w.find('.create-place').exists()).toBe(false)
    expect(w.find('.charge-cost-editor').exists()).toBe(true)
  })

  it('leads to the settings without a currency, and offers no entry', async () => {
    fetchSettings.mockResolvedValue(unset)
    const w = await mounted({ ...charge, cost: null })
    expect(facts(w, 'cost').Cost).toBe('Unknown')
    expect(costNotes(w)).toEqual(['No currency chosen yet: costs cannot be computed.'])
    const choose = w.find('.choose-currency')
    expect(choose.text()).toBe('Choose a currency')
    expect(choose.attributes('href')).toBe('/settings')
    expect(w.find('.charge-cost-editor').exists()).toBe(false)
  })

  it('says nothing more of a cost while the settings are unknown', async () => {
    fetchSettings.mockRejectedValue(new ApiError(500, 'internal', ''))
    const w = await mounted({ ...charge, cost: null })
    expect(facts(w, 'cost').Cost).toBe('Unknown')
    expect(costNotes(w)).toEqual([])
    expect(w.find('.charge-cost-editor').exists()).toBe(false)
  })

  it("says the costs are part of another offer, where the account's leaves them out", async () => {
    const w = await mounted({ ...charge, cost: null }, ['costs'])
    expect(facts(w, 'cost')).toEqual({ Place: 'Maison de Tante Agathe' })
    expect(w.get('.cost .place-link').text()).toBe('Open the place')
    expect(w.get('.cost .place-link').attributes('href')).toBe(
      '/settings/places/5e1f0000-0000-4000-8000-000000000001',
    )
    expect(w.find('.cost .feature-unavailable').text()).toContain(i18n.global.t('limits.costs'))
    expect(w.find('.charge-cost-editor').exists()).toBe(false)
    expect(w.find('.choose-currency').exists()).toBe(false)
  })
})

it('separates reported energy and grid spend from the source valuation', async () => {
  const totals = {
    sessions: 1,
    grid_kwh: 6,
    solar_kwh: 14,
    unknown_kwh: 0,
    grid_spend_minor: 150,
    forgone_minor: 70,
    savings_minor: 280,
  }
  const supply = {
    method: 'reported',
    coverage: 'complete',
    totals,
    valuation: { currency: 'EUR', amount_minor: 200 },
  }
  const w = await mounted({
    ...charge,
    energy: { ...charge.energy, supply },
    cost: { ...charge.cost, energy_kwh: 6, efficiency: null, min_minor: 150, max_minor: 150 },
  })
  for (const label of ['Grid · 6 kWh', 'Solar · 14 kWh', 'Source valuation · €2.00'])
    expect(plain(w.text())).toContain(label)
  expect(w.get('.ring').text()).toContain('70%')
  expect(
    w.findAll('.comparison .bar i').map((i) => (i.element as HTMLElement).style.width),
  ).toEqual(['100%', '30%', '14%'])
  expect(w.get('.cost .cost-note').text()).toContain('Estimated from the tariff')
  const details = w.get('.solar-cost details')
  expect(details.attributes('open')).toBeUndefined()
  expect(plain(w.get('.solar-cost .line').text())).toContain('€1.50')
  expect(plain(w.get('.solar-cost .text-success').text())).toContain('€2.80 · 56%')
  const rows = details
    .findAll('dl > div')
    .map((row) => [row.get('dt').text(), plain(row.get('dd').text())])
  expect(rows).toEqual([
    ['Grid spend', '€1.50'],
    ['Forgone feed-in income', '€0.70'],
    ['Economic cost', '€2.20'],
    ['Without solar', '€5.00'],
    ['Savings vs. all-grid charging', '€2.80'],
  ])
})

it('explains a source conflict without disputing the agreed total', async () => {
  const w = await mounted({
    ...charge,
    energy: {
      ...charge.energy,
      measurement_reason: 'conflict',
      charger: { source: 'external', kwh: 28.12, estimated: false },
    },
  })
  expect(w.get('.reading-conflict').text()).toContain('The readings agree on 28.12')
  expect(w.get('.reading-conflict').text()).not.toContain('The totals disagree')
})

it('keeps unknown supply visible and opens corrections for conflicting readings', async () => {
  const w = await mounted({
    ...charge,
    energy: { ...charge.energy, measurement_reason: 'conflict' },
  })
  expect(w.get('.reading-conflict').text()).toContain('The totals disagree')
  expect(w.get('.energies details:first-of-type').attributes('open')).toBeUndefined()
  expect(w.get('.energies details:last-of-type').attributes('open')).toBeDefined()
  const partial = await mounted({
    ...charge,
    energy: {
      ...charge.energy,
      supply: {
        method: 'reported',
        coverage: 'partial',
        valuation: null,
        totals: {
          sessions: 1,
          grid_kwh: 3,
          solar_kwh: 4,
          unknown_kwh: 2,
          grid_spend_minor: null,
          forgone_minor: null,
          savings_minor: null,
        },
      },
    },
  })
  expect(plain(partial.get('.balance').text())).toContain('Unattributed · 2 kWh')
  const provenance = plain(partial.get('.energies details').text())
  expect(provenance).toContain('Reported split · Partial')
  expect(provenance).not.toContain('Unattributed · 2 kWh')
  expect(partial.findAll('.ring circle')).toHaveLength(3)
  expect(plain(partial.get('.ring').text())).toContain('44.4%')
})

it('shows zero paid separately from lost income on an all-solar charge', async () => {
  const totals = {
    sessions: 1,
    grid_kwh: 0,
    solar_kwh: 32,
    unknown_kwh: 0,
    grid_spend_minor: 0,
    forgone_minor: 192,
    savings_minor: 832,
  }
  const supply = { method: 'reported', coverage: 'complete', valuation: null, totals }
  const w = await mounted({
    ...charge,
    energy: { ...charge.energy, supply },
    cost: { ...charge.cost, energy_kwh: 0, min_minor: 0, max_minor: 0 },
  })
  const summary = w.findAll('.solar-cost > .line').map((row) => plain(row.text()))
  expect(summary).toEqual([
    'Amount paid to supplier €0.00',
    'Lost feed-in income €1.92',
    'Savings from solar €8.32 · 81.3%',
  ])
  expect(w.get('.solar-cost details').text()).toContain('Economic cost')
  expect(w.get('.solar-cost details').attributes('open')).toBeUndefined()
})

it('keeps a missing feed-in price distinct from zero and respects cost access', async () => {
  const example = (forgone: number | null, savings: number | null, source = 'tariff') => ({
    ...charge,
    cost: { ...charge.cost, source, min_minor: 320, max_minor: 320 },
    energy: {
      ...charge.energy,
      battery: { kwh: 28.8, estimated: false, source: 'counter' },
      losses: { kwh: 3.2, pct: 10, estimated: false },
      supply: {
        method: 'reported',
        coverage: 'complete',
        valuation: null,
        totals: {
          sessions: 1,
          grid_kwh: 10,
          solar_kwh: 22,
          unknown_kwh: 0,
          grid_spend_minor: 320,
          forgone_minor: forgone,
          savings_minor: savings,
        },
      },
    },
  })
  const w = await mounted(example(132, 572))
  const text = plain(w.get('.solar-cost').text())
  for (const amount of ['€3.20', '€1.32', '€4.52', '€10.24', '€5.72', '55.9%', '€0.157/kWh'])
    expect(text).toContain(amount)
  const missing = await mounted(example(null, null))
  expect(missing.get('.solar-cost').text()).toContain('Set a feed-in price')
  expect(missing.get('.solar-cost').text()).not.toContain('Economic cost')
  expect((await mounted(example(0, 704))).get('.solar-cost').text()).toContain('€7.04')
  expect((await mounted(example(804, -100))).get('.solar-cost').text()).toContain('Extra cost')
  expect((await mounted(example(132, 572), ['costs'])).find('.solar-cost').exists()).toBe(false)
  expect((await mounted(example(null, null, 'entered'))).find('.solar-cost').exists()).toBe(false)
})

it('shows the vehicle gain without assuming grid energy and compacts a confirmed grid split', async () => {
  const w = await mounted(charge)
  expect(w.get('.gauge span:last-child').attributes('style')).toContain('33%')
  expect(w.find('.grid-only').exists()).toBe(false)
  expect(w.find('.unit-price').exists()).toBe(false)
  const totals = {
    sessions: 1,
    grid_kwh: 30,
    solar_kwh: 0,
    unknown_kwh: 0,
    grid_spend_minor: 600,
    forgone_minor: 0,
    savings_minor: 0,
  }
  const grid = await mounted({
    ...charge,
    energy: {
      ...charge.energy,
      supply: { method: 'reported', coverage: 'complete', totals, valuation: null },
    },
  })
  expect(plain(grid.get('.grid-only').text())).toContain('Grid · 100%')
  expect(grid.find('.ring').exists()).toBe(false)
  expect(grid.find('.solar-cost').exists()).toBe(false)
  const flat = await mounted({
    ...charge,
    cost: { ...charge.cost, min_minor: 600, max_minor: 600 },
  })
  expect(plain(flat.get('.unit-price').text())).toContain('€0.20/kWh')
})

it('shows Free without an approximate unit price only for a zero tariff cost', async () => {
  const free = await mounted({
    ...charge,
    cost: { ...charge.cost, min_minor: 0, max_minor: 0, energy_kwh: 29 },
  })
  expect(facts(free, 'cost').Cost).toBe('Free')
  expect(free.find('.unit-price').exists()).toBe(false)

  const paid = await mounted({
    ...charge,
    cost: { ...charge.cost, min_minor: 1, max_minor: 1, energy_kwh: 29 },
  })
  expect(facts(paid, 'cost').Cost).not.toBe('Free')
  expect(paid.find('.unit-price').exists()).toBe(true)
})

it('leaves the correction open after a conflict is resolved and resets on navigation', async () => {
  const queryClient = testQueryClient()
  const key = chargeKeys.detail('v1', 'x')
  fetchCharge.mockResolvedValue({
    ...charge,
    energy: { ...charge.energy, measurement_reason: 'conflict' },
  })
  const { wrapper } = mountWith(ChargeDetails, { queryClient, props: { vehicle: 'v1', id: 'x' } })
  await flushPromises()
  const editor = () => wrapper.get('.energies details:last-of-type').attributes('open')
  expect(editor()).toBeDefined()
  queryClient.setQueryData(key, {
    ...charge,
    energy: { ...charge.energy, measurement_reason: 'chosen' },
  })
  await flushPromises()
  expect(editor()).toBeDefined()
  queryClient.setQueryData(key, { ...charge, id: 'y' })
  await flushPromises()
  expect(editor()).toBeUndefined()
})
