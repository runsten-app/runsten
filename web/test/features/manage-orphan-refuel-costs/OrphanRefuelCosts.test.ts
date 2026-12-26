import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { OrphanRefuelCosts } from '@/features/manage-orphan-refuel-costs'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import entered from '@fixtures/refuel-cost.json'
import orphans from '@fixtures/refuel-orphans.json'
import refuels from '@fixtures/refuels.json'
import { mountWith } from '@test/utils'

const api = vi.hoisted(() => ({
  fetchOrphanRefuelCosts: vi.fn(),
  fetchRefuels: vi.fn(),
  attachOrphanRefuelCost: vi.fn(),
  deleteOrphanRefuelCost: vi.fn(),
}))
vi.mock('@/entities/refuel', async (original) => ({
  ...(await original<typeof import('@/entities/refuel')>()),
  ...api,
}))

const orphan = orphans.items[0]
let wrapper: VueWrapper | undefined

beforeEach(() => {
  for (const f of Object.values(api)) f.mockReset()
  i18n.global.locale.value = 'en'
  api.fetchOrphanRefuelCosts.mockResolvedValue(orphans.items)
  api.fetchRefuels.mockResolvedValue({ items: [refuels.items[0], entered], next_cursor: null })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

const plain = (s = '') => s.replace(/\s+/g, ' ').trim()

async function section() {
  wrapper = mountWith(OrphanRefuelCosts, { attachTo: document.body }).wrapper
  await flushPromises()
  return wrapper
}
const w = () => {
  if (!wrapper) throw new Error('not mounted')
  return wrapper
}
const click = async (el: Element | null | undefined) => {
  ;(el as HTMLElement | null)?.click()
  await flushPromises()
}
const button = (text: string) =>
  [...document.querySelectorAll('[role="dialog"] button')].find(
    (b) => b.textContent?.trim() === text,
  )
const open = async (selector: string) => {
  await w().find(selector).trigger('click')
  await flushPromises()
}
const alert = () => document.querySelector('[role="dialog"] .v-alert')?.textContent?.trim()

describe('OrphanRefuelCosts', () => {
  it('lists each cost without a refuel', async () => {
    await section()
    expect(w().find('h3').text()).toBe('Fuel costs without a refuel')
    const facts = w()
      .findAll('.orphan .fact')
      .map((f) => [f.find('dt').text(), plain(f.find('dd').text())])
    expect(facts).toEqual([
      ['Amount', '€42.00'],
      ['Litres', '30 l'],
      ['Note', 'Tank & Rast'],
    ])
    expect(w().find('.attach-orphan').attributes('aria-label')).toBe('Attach to a refuel, €42.00')
  })

  it('shows nothing at all without any', async () => {
    api.fetchOrphanRefuelCosts.mockResolvedValue([])
    await section()
    expect(w().find('section').exists()).toBe(false)
  })

  it('tells a failure to read them', async () => {
    api.fetchOrphanRefuelCosts.mockRejectedValue(new ApiError(500, 'internal', ''))
    await section()
    expect(w().find('.v-alert').text()).toContain('could not be loaded')
  })

  it('attaches a cost to a refuel chosen among those around its window', async () => {
    api.attachOrphanRefuelCost.mockResolvedValue(refuels.items[0])
    await section()
    await open('.attach-orphan')
    expect(api.fetchRefuels).toHaveBeenCalledWith(orphan?.vehicle_id, {
      from: '2026-09-28T07:00:00.000Z',
      to: '2026-09-29T08:00:00.000Z',
    })
    const labels = [...document.querySelectorAll('[role="dialog"] .v-radio label')].map((l) =>
      plain(l.textContent ?? ''),
    )
    expect(labels).toHaveLength(2)
    expect(labels[0]).toContain('56.8 l')
    expect(labels[1]).toContain('56.1 l · €987.50 entered')
    await click(document.querySelector('[role="dialog"] input[type="radio"]'))
    await click(document.querySelector('.confirm-attach'))
    expect(api.attachOrphanRefuelCost).toHaveBeenCalledWith(
      orphan?.id,
      orphan?.vehicle_id,
      refuels.items[0]?.id,
    )
    expect(w().find('[role="status"]').text()).toBe('Cost attached to the refuel.')
    expect(document.activeElement).toBe(w().find('h3').element)
  })

  it.each([
    [
      new ApiError(409, 'refuel_has_cost', ''),
      'This refuel already has an entered cost: delete it on the refuel first, or choose another one.',
    ],
    [new ApiError(404, 'not_found', ''), 'This cost or this refuel no longer exists.'],
    [new ApiError(500, 'internal', ''), 'The cost could not be attached. Try again later.'],
  ])('tells a refusal %o', async (error, text) => {
    api.attachOrphanRefuelCost.mockRejectedValue(error)
    await section()
    await open('.attach-orphan')
    await click(document.querySelector('[role="dialog"] input[type="radio"]'))
    await click(document.querySelector('.confirm-attach'))
    expect(alert()).toBe(text)
  })

  it('says when no refuel is around its window', async () => {
    api.fetchRefuels.mockResolvedValue({ items: [], next_cursor: null })
    await section()
    await open('.attach-orphan')
    expect(document.querySelector('[role="dialog"] .none')?.textContent?.trim()).toBe(
      'No refuel around this time: delete the cost, or keep it here.',
    )
  })

  it('deletes a cost once confirmed, and stays to say so when it was the last', async () => {
    api.deleteOrphanRefuelCost.mockResolvedValue(undefined)
    await section()
    await open('.delete-orphan')
    expect(document.querySelector('[role="dialog"] p')?.textContent?.trim()).toBe(
      'The cost of €42.00 is deleted for good.',
    )
    api.fetchOrphanRefuelCosts.mockResolvedValue([])
    await click(document.querySelector('.confirm-delete'))
    expect(api.deleteOrphanRefuelCost).toHaveBeenCalledWith(orphan?.id)
    expect(w().find('.orphan').exists()).toBe(false)
    expect(w().find('[role="status"]').text()).toBe('Cost deleted.')
    expect(document.activeElement).toBe(w().find('h3').element)
  })

  it('tells a failed deletion in the dialog, and a cancel keeps the cost', async () => {
    api.deleteOrphanRefuelCost.mockRejectedValue(new ApiError(500, 'internal', ''))
    await section()
    await open('.delete-orphan')
    await click(document.querySelector('.confirm-delete'))
    expect(alert()).toBe('The cost could not be deleted. Try again later.')
    await click(button('Cancel'))
    expect(w().find('.orphan').exists()).toBe(true)
    expect(document.activeElement).toBe(w().find('.delete-orphan').element)
  })
})
