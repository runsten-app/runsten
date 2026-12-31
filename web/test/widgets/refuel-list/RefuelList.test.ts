import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import { RefuelList } from '@/widgets/refuel-list'
import cost from '@fixtures/refuel-cost.json'
import refuels from '@fixtures/refuels.json'
import estimates from '@fixtures/refuels-estimates.json'
import session from '@fixtures/session.json'
import settings from '@fixtures/settings.json'
import unset from '@fixtures/settings-unset.json'
import { sessionKeys } from '@/entities/session'
import { heard, mountWith, seen, testQueryClient } from '@test/utils'

const api = vi.hoisted(() => ({ fetchRefuels: vi.fn() }))
const fetchSettings = vi.hoisted(() => vi.fn())
vi.mock('@/entities/settings', async (original) => ({
  ...(await original<typeof import('@/entities/settings')>()),
  fetchSettings,
}))
vi.mock('@/entities/refuel', async (original) => ({
  ...(await original<typeof import('@/entities/refuel')>()),
  ...api,
}))

let wrapper: VueWrapper | undefined

beforeEach(() => {
  api.fetchRefuels.mockReset()
  api.fetchRefuels.mockResolvedValue(refuels)
  i18n.global.locale.value = 'en'
  fetchSettings.mockReset()
  fetchSettings.mockResolvedValue(settings)
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

async function list(props: Record<string, unknown> = {}, queryClient = testQueryClient()) {
  wrapper = mountWith(RefuelList, { queryClient, props: { vehicle: 'v1', ...props } }).wrapper
  await flushPromises()
  return wrapper
}
const rows = () => wrapper?.findAll('.refuel-summary') ?? []
const part = (selector: string, row = 0) => rows()[row]?.find(selector).element as Element
const plain = (s: string) => s.replace(/\s+/g, ' ').trim()

describe('RefuelList', () => {
  it('tells when, where, about how much went in, and the levels', async () => {
    const w = await list()
    expect(api.fetchRefuels).toHaveBeenCalledWith('v1', {
      from: undefined,
      to: undefined,
      cursor: undefined,
    })
    expect(w.findAll('.day h2')).toHaveLength(1)
    expect(rows()).toHaveLength(2)
    const [first, second] = rows()
    expect(first?.find('.where').text()).toBe('Maison de Tante Agathe')
    expect(seen(part('.figures'))).toBe('≈ 56.8 l · 14 → 65.5 l')
    expect(heard(part('.figures'))).toBe('about 56.8 l · Level from 14 l to 65.5 l')
    expect(first?.find('.paid').exists()).toBe(false)
    // No place nor address: nothing said of where.
    expect(second?.find('.where').exists()).toBe(false)
    expect(w.find('.end').text()).toBe('No more refuels.')
  })

  it('tells a filling far apart in time as an interval', async () => {
    await list()
    expect(rows()[0]?.find('.when').text()).not.toContain('between')
    expect(plain(rows()[1]?.find('.when').text() ?? '')).toMatch(/^Happened between .+ and .+$/)
  })

  it("shows the receipt's litres, the amount and the price of a litre once entered", async () => {
    api.fetchRefuels.mockResolvedValue({ items: [cost], next_cursor: null })
    await list()
    expect(seen(part('.litres'))).toBe('56.1 l')
    expect(seen(part('.cost'))).toBe('€987.50')
    expect(seen(part('.price'))).toBe('€17.596/l')
  })

  it('marks a price computed from the estimate', async () => {
    const item = { ...cost, cost: { ...cost.cost, amount_minor: 10000, litres: null } }
    api.fetchRefuels.mockResolvedValue({ items: [item], next_cursor: null })
    await list()
    expect(seen(part('.price'))).toBe('≈ €1.762/l')
    expect(heard(part('.price'))).toBe('about €1.762/l')
  })

  it('asks the next page on demand, and says when that fails', async () => {
    api.fetchRefuels
      .mockResolvedValueOnce({ items: [refuels.items[0]], next_cursor: 'next' })
      .mockRejectedValueOnce(new ApiError(500, 'internal', ''))
      .mockResolvedValueOnce({ items: [refuels.items[1]], next_cursor: null })
    const w = await list()
    await w.find('.load-more').trigger('click')
    await flushPromises()
    expect(api.fetchRefuels).toHaveBeenLastCalledWith(
      'v1',
      expect.objectContaining({ cursor: 'next' }),
    )
    expect(w.find('.v-alert').text()).toBe('More refuels could not be loaded. Try again.')
    await w.find('.load-more').trigger('click')
    await flushPromises()
    expect(rows()).toHaveLength(2)
    expect(w.find('.end').exists()).toBe(true)
  })

  it.each([
    [{}, 'No refuel recorded yet.'],
    [{ from: '2026-09-01T00:00:00Z' }, 'No refuel in this period.'],
  ])('says there is none %o', async (props, text) => {
    api.fetchRefuels.mockResolvedValue({ items: [], next_cursor: null })
    const w = await list(props)
    expect(w.find('.empty').text()).toBe(text)
  })

  it('says the list could not be loaded', async () => {
    api.fetchRefuels.mockRejectedValue(new ApiError(500, 'internal', ''))
    const w = await list()
    expect(w.find('.v-alert').text()).toBe(
      'The refuels could not be loaded. Try again in a moment.',
    )
  })

  it("offers to enter each refuel's cost, its button told apart by when it happened", async () => {
    const w = await list()
    const buttons = w.findAll('.refuel-cost-editor .toggle')
    expect(buttons).toHaveLength(2)
    for (const [i, item] of refuels.items.entries()) {
      expect(buttons[i]?.attributes('id')).toBe(`refuel-cost-toggle-${item.id}`)
      expect(buttons[i]?.attributes('aria-describedby')).toBe(`refuel-when-${item.id}`)
    }
    expect(w.find('.no-currency').exists()).toBe(false)
  })

  it('leads to the currency rather than to a form without one', async () => {
    fetchSettings.mockResolvedValue(unset)
    const w = await list()
    expect(w.find('.no-currency a').attributes('href')).toBe('/settings')
    expect(w.find('.refuel-cost-editor').exists()).toBe(false)
  })

  it('says nothing of costs where the offer leaves them out', async () => {
    fetchSettings.mockResolvedValue(unset)
    const queryClient = testQueryClient()
    queryClient.setQueryData(sessionKeys.current(), {
      ...session,
      limits: { history_from: null, unavailable: ['costs'], unread_vehicles: [] },
    })
    const w = await list({}, queryClient)
    expect(w.find('.refuel-cost-editor').exists()).toBe(false)
    expect(w.find('.no-currency').exists()).toBe(false)
  })

  // The fixture's first refuel has an estimate, its second no known country.
  const estimated = estimates.items[0]
  const only = (...items: unknown[]) =>
    api.fetchRefuels.mockResolvedValue({ items, next_cursor: null })

  it('shows an estimate as one, with what it rests on, and credits the prices once', async () => {
    only(estimated, {
      ...estimated,
      id: 'r2',
      estimate: { ...estimated?.estimate, fuel: 'diesel' },
    })
    const w = await list()
    expect(seen(part('.cost'))).toBe('≈ €113.50')
    expect(heard(part('.cost'))).toBe('about €113.50')
    expect(rows()[0]?.find('.price').text()).toBe('€2.00/l')
    expect(rows()[0]?.find('.basis').text()).toBe(
      'Estimated at the average petrol price in France, week of 28 September',
    )
    expect(rows()[1]?.find('.basis').text()).toContain('diesel price')
    expect(w.findAll('.fuel-price-credits')).toHaveLength(1)
  })

  const without = (gap: string, code: string | null) => ({
    ...estimated,
    estimate: null,
    estimate_gap: gap,
    country: code && { code, source: 'address' },
  })

  it.each([
    [
      'pending',
      null,
      'The average price for this refuel is not known yet. The estimate will appear by itself.',
    ],
    ['no_country', null, 'No estimate: the country is not known.'],
    ['no_price', 'CH', 'No estimate: no average price is known for this refuel in Switzerland.'],
    ['no_price', null, 'No estimate: no average price is known for this refuel.'],
  ])('says why there is no estimate: %s, %s', async (gap, code, text) => {
    only(without(gap, code))
    const w = await list()
    expect(rows()[0]?.find('.gap').text()).toBe(text)
    expect(w.find('.cost').exists()).toBe(false)
    expect(w.find('.fuel-price-credits').exists()).toBe(false)
    expect(w.find('.refuel-country-editor .toggle').text()).toBe(
      code ? 'Change the country' : 'Choose the country',
    )
  })

  it('reads a list with a pending estimate again, for two minutes at most', async () => {
    vi.useFakeTimers()
    try {
      only(without('pending', null))
      await list()
      await vi.advanceTimersByTimeAsync(10_000)
      expect(api.fetchRefuels).toHaveBeenCalledTimes(2)
      await vi.advanceTimersByTimeAsync(5 * 60_000)
      expect(api.fetchRefuels).toHaveBeenCalledTimes(13)
    } finally {
      vi.useRealTimers()
    }
  })

  it('gives a refuel that turns pending later its own two minutes', async () => {
    vi.useFakeTimers()
    try {
      const first = without('pending', null)
      const queryClient = testQueryClient()
      only(first)
      await list({}, queryClient)
      await vi.advanceTimersByTimeAsync(5 * 60_000)
      const before = api.fetchRefuels.mock.calls.length
      only({ ...first, id: 'r2' }, first)
      await queryClient.invalidateQueries()
      await vi.advanceTimersByTimeAsync(20_000)
      expect(api.fetchRefuels.mock.calls.length).toBe(before + 3)
    } finally {
      vi.useRealTimers()
    }
  })

  it('offers no country in a currency without average prices', async () => {
    only(without('no_currency', 'SE'))
    const w = await list()
    expect(rows()[0]?.find('.gap').text()).toBe(
      'No estimate: no average price is known in the currency of your account.',
    )
    expect(w.find('.refuel-country-editor').exists()).toBe(false)
  })

  it('reads a list once without a pending estimate', async () => {
    vi.useFakeTimers()
    try {
      only(estimated)
      await list()
      await vi.advanceTimersByTimeAsync(60_000)
      expect(api.fetchRefuels).toHaveBeenCalledTimes(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('shows neither an estimate nor its lack beside an entered cost', async () => {
    only({ ...cost, estimate: estimated?.estimate, estimate_gap: 'pending' })
    const w = await list()
    expect(seen(part('.cost'))).toBe('€987.50')
    for (const s of ['.estimate', '.basis', '.gap', '.fuel-price-credits'])
      expect(w.find(s).exists()).toBe(false)
  })

  it('offers no country while the estimates are off', async () => {
    const w = await list()
    for (const s of ['.estimate', '.basis', '.gap', '.refuel-country-editor'])
      expect(w.find(s).exists()).toBe(false)
  })

  it('offers no correction where the offer leaves the costs out', async () => {
    only(estimated)
    const queryClient = testQueryClient()
    queryClient.setQueryData(sessionKeys.current(), {
      ...session,
      limits: { history_from: null, unavailable: ['costs'], unread_vehicles: [] },
    })
    const w = await list({}, queryClient)
    expect(w.find('.refuel-country-editor').exists()).toBe(false)
  })
})
