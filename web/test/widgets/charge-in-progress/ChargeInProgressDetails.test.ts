import { reactive } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { sessionKeys } from '@/entities/session'
import { ChargeInProgressDetails } from '@/widgets/charge-in-progress'
import type { ChargeInProgress } from '@/entities/charge'
import charging from '@fixtures/charging.json'
import session from '@fixtures/session.json'
import settings from '@fixtures/settings.json'
import unset from '@fixtures/settings-unset.json'
import { mountWith, seen, testQueryClient } from '@test/utils'

// The public build's: no page lifts the limits.
vi.mock('@/entities/session/extensions', () => ({ limitsPage: null }))

const { fetchSettings } = vi.hoisted(() => ({ fetchSettings: vi.fn() }))
vi.mock('@/entities/settings', async (original) => ({
  ...(await original<typeof import('@/entities/settings')>()),
  fetchSettings,
}))

const open = charging.charge as ChargeInProgress

beforeEach(() => {
  fetchSettings.mockReset()
  fetchSettings.mockResolvedValue(settings)
})
afterEach(() => {
  vi.useRealTimers()
})

const plain = (s: string) => s.replace(/\s+/g, ' ').trim()

// mounted shows the charge in progress at now; its latest reading is at 23:12.
async function mounted(now: string, charge: ChargeInProgress = open, unavailable: string[] = []) {
  vi.useFakeTimers({ now: Date.parse(now), toFake: ['Date'] })
  const queryClient = testQueryClient()
  queryClient.setQueryData(sessionKeys.current(), {
    ...session,
    limits: unavailable.length ? { history_from: null, unavailable, unread_vehicles: [] } : null,
  })
  const { wrapper } = mountWith(ChargeInProgressDetails, { queryClient, props: { charge } })
  await flushPromises()
  return wrapper
}

type Wrapper = Awaited<ReturnType<typeof mounted>>

function facts(w: Wrapper, card: string) {
  return Object.fromEntries(
    w.findAll(`.${card} .fact`).map((f) => [f.find('dt').text(), seen(f.find('.value').element)]),
  )
}

describe('ChargeInProgressDetails', () => {
  it('shows the highest current so far and the phases, for a car that tells them', async () => {
    const w = await mounted('2026-09-28T23:13:00Z', { ...open, max_current_a: 16, phases: 3 })
    expect(facts(w, 'figures')).toMatchObject({ 'Highest current': '16 A', Phases: '3' })
    const none = await mounted('2026-09-28T23:13:00Z')
    expect(facts(none, 'figures')).not.toHaveProperty('Phases')
  })

  it('is headed with the day it was first seen charging', async () => {
    const w = await mounted('2026-09-29T00:30:00Z', {
      ...open,
      start: { after: '2026-09-28T21:30:00Z', before: '2026-09-29T00:10:00Z' },
    })
    expect(w.find('header').text()).toContain('Tuesday, 29 September 2026')
  })

  it('shows what the charge added so far, its power and its cost so far', async () => {
    const w = await mounted('2026-09-28T23:13:00Z')
    expect(w.find('h1').text()).toBe('Charge in progress')
    expect(w.find('.stopped').exists()).toBe(false)
    // Read once more after its latest reading charging: paused.
    expect(w.find('.state').text()).toBe('Paused')
    expect(plain(facts(w, 'when')['Latest reading'] ?? '')).toBe('23:12 (1 min ago)')
    expect(facts(w, 'figures')).toMatchObject({
      Type: 'AC',
      'State of charge': '40% → 52%',
      Target: '80%',
    })
    expect(facts(w, 'charging-flow')['Vehicle power']).toBe('7.4 kW')
    expect(facts(w, 'energies')).toMatchObject({
      'Energy (from state of charge)': '9.6 kWh',
      'Energy (from charging power)': '9.1 kWh',
    })
    const cost = facts(w, 'cost')
    expect(cost['Place']).toContain('Maison de Tante Agathe')
    expect(cost['Cost so far']).toContain('€1.73')
    expect(w.find('.cost-note').text()).toBe(
      'Estimated from the tariff of Maison de Tante Agathe, up to the latest reading',
    )
  })

  it('says it is in progress while it charges', async () => {
    const w = await mounted('2026-09-28T23:13:00Z', { ...open, charging_at: open.read_at })
    expect(w.find('.state').text()).toBe('In progress')
  })

  // The collector stopped reading: never a charge that seems to go on.
  it('tells the readings stopped past 15 minutes', async () => {
    const w = await mounted('2026-09-28T23:40:00Z')
    expect(w.find('.state').text()).toBe('Readings stopped')
    expect(plain(w.find('.stopped').text())).toBe(
      'Nothing was read after 23:12: the charge may have ended since, unseen. It is shown as it was at its latest reading.',
    )
  })

  it('tells why the cost is unknown, and nothing of it without the costs', async () => {
    fetchSettings.mockResolvedValue(unset)
    let w = await mounted('2026-09-28T23:13:00Z', { ...open, cost: null })
    expect(facts(w, 'cost')['Cost so far']).toBe('Unknown')
    expect(w.find('.cost-note').text()).toContain('No currency chosen yet')
    vi.useRealTimers()
    w = await mounted('2026-09-28T23:13:00Z', open, ['costs'])
    expect(facts(w, 'cost')['Cost so far']).toBeUndefined()
  })
})

it('distinguishes live vehicle and charger power and expires the paths independently', async () => {
  const active = reactive<ChargeInProgress>({ ...open, charging_at: open.read_at })
  const w = await mounted('2026-09-28T23:13:00Z', active)
  expect(w.find('.power-vehicle .moving').exists()).toBe(true)
  expect(w.find('.power-charger').exists()).toBe(false)
  expect(w.find('.moving .plug + .cable').exists()).toBe(true)
  const sample = {
    ...active,
    charger_power: { supply: null, power_w: 7200, sampled_at: '2026-09-28T23:11:30Z' },
  }
  active.charger_power = sample.charger_power
  await flushPromises()
  expect(w.find('.plug').exists()).toBe(false)
  expect(w.findAll('.cable')).toHaveLength(1)
  expect(w.get('.power-charger').text()).toContain('Last sample')
  expect(w.get('.power-charger time').attributes('datetime')).toBe(sample.charger_power.sampled_at)
  expect(w.findAll('.moving')).toHaveLength(1)
  active.charger_power = { supply: null, power_w: 7200, sampled_at: open.read_at }
  await flushPromises()
  expect(w.findAll('.moving')).toHaveLength(2)
  expect(facts(w, 'charging-flow')['Charger power']).toBe('7.2 kW')
  active.charging_at = open.charging_at
  await flushPromises()
  expect(w.find('.moving').exists()).toBe(false)
  active.charging_at = open.read_at
  active.power_w = 0
  active.charger_power = null
  await flushPromises()
  expect(w.find('.moving').exists()).toBe(false)
  w.unmount()
})

it('does not refresh old vehicle power on a status-only update', async () => {
  const active = reactive<ChargeInProgress>({
    ...open,
    charging_at: open.read_at,
    power_at: '2026-09-28T23:10:00Z',
  })
  const w = await mounted('2026-09-28T23:13:00Z', active)
  expect(w.get('.power-vehicle time').attributes('datetime')).toBe(active.power_at)
  expect(w.get('.power-vehicle').text()).toContain('Last sample')
  expect(w.find('.moving').exists()).toBe(false)
  active.power_at = null
  await flushPromises()
  expect(w.find('.power-vehicle time').exists()).toBe(false)
  expect(w.find('.moving').exists()).toBe(false)
  w.unmount()
})

it('stops motion in the background and rechecks timestamps before resuming', async () => {
  const w = await mounted('2026-09-28T23:13:00Z', { ...open, charging_at: open.read_at })
  const hidden = vi.spyOn(document, 'hidden', 'get')
  try {
    hidden.mockReturnValue(true)
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(w.find('.moving').exists()).toBe(false)
    vi.setSystemTime(new Date('2026-09-28T23:15:00Z'))
    hidden.mockReturnValue(false)
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(w.find('.moving').exists()).toBe(false)
    expect(w.get('.power-vehicle').text()).toContain('Last sample')
  } finally {
    hidden.mockRestore()
    w.unmount()
  }
})

it('draws the reported battery level, including zero, and leaves missing data unknown', async () => {
  const active = reactive<ChargeInProgress>({ ...open, charging_at: open.read_at })
  const w = await mounted('2026-09-28T23:13:00Z', active)
  expect(w.get('.vehicle text').text()).toBe('52%')
  expect(w.get('.vehicle .level').attributes('stroke-dasharray')).toBe('52 100')
  expect(w.get('.goal').text()).toBe('Target · 80%')
  expect(w.get('.vehicle .target').attributes('transform')).toBe('rotate(288)')
  active.target_soc_pct = null
  await flushPromises()
  expect(w.find('.goal, .vehicle .target').exists()).toBe(false)
  active.soc_pct = 0
  await flushPromises()
  expect(w.get('.vehicle text').text()).toBe('0%')
  active.soc_pct = null
  active.target_soc_pct = 80
  await flushPromises()
  expect(w.get('.vehicle .target').attributes('transform')).toBe('rotate(288)')
  expect(w.find('.vehicle .tip').exists()).toBe(false)
  expect(w.find('.vehicle text').exists()).toBe(false)
  expect(w.find('.vehicle .level').exists()).toBe(false)
  w.unmount()
})

it('shows only fresh allocations and animates active sources without controls', async () => {
  const charger = {
    power_w: 7400,
    sampled_at: open.read_at,
    supply: { solar_w: 4200, sampled_at: '2026-09-28T23:11:56Z' },
  }
  const active = reactive<ChargeInProgress>({
    ...open,
    charging_at: open.read_at,
    charger_power: charger,
  })
  const w = await mounted('2026-09-28T23:13:00Z', active)
  expect(w.find('.charging-flow input, .charging-flow button').exists()).toBe(false)
  expect(w.findAll('.travel')).toHaveLength(2)
  expect(w.find('.moving .tip').exists()).toBe(true)
  expect(w.findAll('.stream')).toHaveLength(2)
  expect(facts(w, 'charging-flow')).toMatchObject({ Solar: '4.2 kW', Grid: '3.2 kW' })
  active.charger_power = { ...charger, supply: { ...charger.supply, solar_w: 0 } }
  await flushPromises()
  expect(w.get('.solar').text()).toContain('Solar')
  expect(w.find('.solar .stream').exists()).toBe(false)
  expect(w.find('.grid .stream').exists()).toBe(true)
  active.charger_power = { ...charger, supply: { ...charger.supply, solar_w: 7400 } }
  await flushPromises()
  expect(w.find('.grid .stream').exists()).toBe(false)
  active.charging_at = open.charging_at
  await flushPromises()
  expect(w.find('.sources').exists()).toBe(false)
  active.charging_at = open.read_at
  active.charger_power = {
    ...charger,
    supply: { ...charger.supply, sampled_at: '2026-09-28T23:11:30Z' },
  }
  await flushPromises()
  expect(w.find('.sources').exists()).toBe(false)
  expect(w.find('.moving .cable').exists()).toBe(true)
  active.charger_power = { ...charger, power_w: 0, supply: null }
  await flushPromises()
  expect(w.find('.moving .cable').exists()).toBe(false)
  w.unmount()
})
