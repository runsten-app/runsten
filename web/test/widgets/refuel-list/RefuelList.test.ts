import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import { RefuelList } from '@/widgets/refuel-list'
import cost from '@fixtures/refuel-cost.json'
import refuels from '@fixtures/refuels.json'
import { heard, mountWith, seen } from '@test/utils'

const api = vi.hoisted(() => ({ fetchRefuels: vi.fn() }))
vi.mock('@/entities/refuel', async (original) => ({
  ...(await original<typeof import('@/entities/refuel')>()),
  ...api,
}))

let wrapper: VueWrapper | undefined

beforeEach(() => {
  api.fetchRefuels.mockReset()
  api.fetchRefuels.mockResolvedValue(refuels)
  i18n.global.locale.value = 'en'
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

async function list(props: Record<string, unknown> = {}) {
  wrapper = mountWith(RefuelList, { props: { vehicle: 'v1', ...props } }).wrapper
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
})
