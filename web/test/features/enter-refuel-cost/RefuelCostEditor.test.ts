import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Refuel } from '@/entities/refuel'
import { RefuelCostEditor } from '@/features/enter-refuel-cost'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import entered from '@fixtures/refuel-cost.json'
import refuels from '@fixtures/refuels.json'
import settings from '@fixtures/settings.json'
import { mountWith } from '@test/utils'

const api = vi.hoisted(() => ({ setRefuelCost: vi.fn(), deleteRefuelCost: vi.fn() }))
vi.mock('@/entities/refuel', async (original) => ({
  ...(await original<typeof import('@/entities/refuel')>()),
  ...api,
}))

const eur = { code: 'EUR', minor_digits: 2 }
const bare = refuels.items[0] as Refuel
const id = bare.id
let wrapper: VueWrapper | undefined

beforeEach(() => {
  for (const f of Object.values(api)) f.mockReset()
  i18n.global.locale.value = 'en'
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

function editor(refuel: Refuel = bare) {
  wrapper = mountWith(RefuelCostEditor, {
    props: { vehicle: 'v1', refuel, currency: eur, limits: settings.limits.entered_cost },
    attachTo: document.body,
  }).wrapper
  return wrapper
}

const w = () => {
  if (!wrapper) throw new Error('not mounted')
  return wrapper
}
// The IDs hold the refuel's, whose colons and point a selector would have to escape.
const element = (name: string) => document.getElementById(`refuel-cost-${name}-${id}`)
const input = (name: string) => w().find<HTMLInputElement>(`[id="refuel-cost-${name}-${id}"]`)
const toggle = () => w().find<HTMLButtonElement>('.toggle')
async function open() {
  await toggle().trigger('click')
  await flushPromises()
}
async function submit() {
  await w().find('form').trigger('submit')
  await flushPromises()
}
const summary = () =>
  w()
    .findAll('.error-summary li')
    .map((li) => li.text())
const status = () => w().find('[role="status"]').text()

describe('RefuelCostEditor', () => {
  it('opens an empty form under its button, its first field focused', async () => {
    editor()
    expect(toggle().text()).toBe('Enter the cost')
    expect(toggle().attributes('aria-expanded')).toBe('false')
    await open()
    expect(toggle().attributes('aria-controls')).toBe(`refuel-cost-form-${id}`)
    expect(w().find('form').attributes('id')).toBe(`refuel-cost-form-${id}`)
    expect(document.activeElement).toBe(element('amount'))
    expect(input('amount').element.value).toBe('')
  })

  it('tells what is wrong in a summary that leads to the field', async () => {
    editor()
    await open()
    await input('litres').setValue('0')
    await submit()
    expect(api.setRefuelCost).not.toHaveBeenCalled()
    expect(summary()).toEqual([
      'Amount paid: Required.',
      'Litres (optional): More than 0, at most 500 l.',
    ])
    expect(document.activeElement).toBe(w().find('.error-summary').element)
    expect(input('amount').attributes('aria-invalid')).toBe('true')
    await w().findAll('.error-summary a')[1]?.trigger('click')
    await flushPromises()
    expect(document.activeElement).toBe(element('litres'))
  })

  it('saves what was paid, closes, and says so on its button', async () => {
    api.setRefuelCost.mockResolvedValue(entered)
    editor()
    await open()
    await input('amount').setValue('89,50')
    await input('litres').setValue('48.2')
    await submit()
    expect(api.setRefuelCost).toHaveBeenCalledWith('v1', id, {
      amount_minor: 8950,
      litres: 48.2,
      note: null,
    })
    expect(w().find('form').exists()).toBe(false)
    expect(document.activeElement).toBe(toggle().element)
    expect(status()).toBe('Cost saved.')
  })

  it.each([
    [
      new ApiError(400, 'invalid_body', 'body.note: too long'),
      'Runsten refused the cost: body.note: too long',
    ],
    [
      new ApiError(404, 'not_found', ''),
      'This refuel no longer exists: the refuels were detected again. Reload the page.',
    ],
    [new ApiError(0, 'network', ''), 'Runsten cannot be reached. Try again in a moment.'],
    [new ApiError(500, 'internal', ''), 'Something went wrong. Try again later.'],
  ])('tells a refusal %o in the summary, the form open', async (error, text) => {
    api.setRefuelCost.mockRejectedValue(error)
    editor()
    await open()
    await input('amount').setValue('8')
    await submit()
    expect(summary()).toEqual([text])
    expect(w().find('form').exists()).toBe(true)
  })

  it('starts from the entered cost, and a cancel sends nothing', async () => {
    editor(entered as Refuel)
    expect(toggle().text()).toBe('Change the entered cost')
    await open()
    expect(input('amount').element.value).toBe('987.50')
    expect(input('litres').element.value).toBe('56.12')
    await w().find('.cancel').trigger('click')
    await flushPromises()
    expect(w().find('form').exists()).toBe(false)
    expect(api.setRefuelCost).not.toHaveBeenCalled()
  })

  it('deletes the entered cost after a confirmation, and says so', async () => {
    api.deleteRefuelCost.mockResolvedValue(undefined)
    editor(entered as Refuel)
    await w().find('.delete-cost').trigger('click')
    await flushPromises()
    const dialog = document.querySelector('[role="dialog"]')
    expect(
      document.getElementById(dialog?.getAttribute('aria-labelledby') ?? '')?.textContent?.trim(),
    ).toBe('Delete the entered cost?')
    ;(document.querySelector('.confirm-delete') as HTMLElement | null)?.click()
    await flushPromises()
    expect(api.deleteRefuelCost).toHaveBeenCalledWith('v1', id)
    expect(status()).toBe('Entered cost deleted.')
    expect(document.activeElement).toBe(toggle().element)
  })

  it('tells a failed deletion in the dialog', async () => {
    api.deleteRefuelCost.mockRejectedValue(new ApiError(500, 'internal', ''))
    editor(entered as Refuel)
    await w().find('.delete-cost').trigger('click')
    await flushPromises()
    ;(document.querySelector('.confirm-delete') as HTMLElement | null)?.click()
    await flushPromises()
    expect(document.querySelector('[role="dialog"] .v-alert')?.textContent).toContain(
      'The cost could not be deleted.',
    )
  })
})
