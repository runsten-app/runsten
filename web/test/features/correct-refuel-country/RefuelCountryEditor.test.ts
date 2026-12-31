import { flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Refuel } from '@/entities/refuel'
import type { FuelEstimates } from '@/entities/settings'
import { RefuelCountryEditor } from '@/features/correct-refuel-country'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import estimates from '@fixtures/refuels-estimates.json'
import settings from '@fixtures/settings.json'
import { mountWith, testQueryClient } from '@test/utils'

const api = vi.hoisted(() => ({ setRefuelCountry: vi.fn(), deleteRefuelCountry: vi.fn() }))
vi.mock('@/entities/refuel', async (original) => ({
  ...(await original<typeof import('@/entities/refuel')>()),
  ...api,
}))

const countries = settings.fuel_estimates.countries as FuelEstimates['countries']
const refuel = estimates.items[0] as Refuel
const id = refuel.id
const entered: Refuel = { ...refuel, country: { code: 'LU', source: 'entered' } }

let unmount = () => {}
beforeEach(() => {
  api.setRefuelCountry.mockReset()
  api.deleteRefuelCountry.mockReset()
  i18n.global.locale.value = 'en'
})
afterEach(() => unmount())

function editor(r: Refuel = refuel) {
  const queryClient = testQueryClient()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const { wrapper } = mountWith(RefuelCountryEditor, {
    queryClient,
    props: { vehicle: 'v1', refuel: r, countries },
    attachTo: document.body,
  })
  unmount = () => wrapper.unmount()
  return { wrapper, invalidate }
}
type Wrapper = ReturnType<typeof editor>['wrapper']
const toggle = (w: Wrapper) => w.find<HTMLButtonElement>('.toggle')
const select = (w: Wrapper) => w.findComponent({ name: 'VSelect' })
async function openForm(w: Wrapper) {
  await toggle(w).trigger('click')
  await flushPromises()
}
async function submit(w: Wrapper) {
  await w.find('form').trigger('submit')
  await flushPromises()
}

describe('RefuelCountryEditor', () => {
  it('opens on the current country, in two groups, its IDs holding the refuel', async () => {
    const { wrapper } = editor()
    expect(toggle(wrapper).attributes('aria-describedby')).toBe(`refuel-when-${id}`)
    expect(toggle(wrapper).attributes('aria-expanded')).toBe('false')
    await openForm(wrapper)
    expect(toggle(wrapper).attributes('aria-controls')).toBe(`refuel-country-form-${id}`)
    expect(document.activeElement?.id).toBe(`refuel-country-${id}`)
    expect(select(wrapper).props('modelValue')).toBe('FR')
    const items = select(wrapper).props('items') as {
      type?: string
      value?: string
      text?: string
    }[]
    const groups = items.filter((i) => i.type === 'subheader').map((i) => i.text)
    expect(groups).toEqual(['Average price known', 'No average price'])
    const split = items.findIndex((i) => i.text === 'No average price')
    expect(split - 1).toBe(countries.length)
    expect(
      items
        .slice(split + 1)
        .map((i) => i.value)
        .sort(),
    ).toEqual('AD AL BA CH GB IS LI MC MD ME MK NO RS SM TR UA'.split(' '))
    expect(wrapper.find('.own').exists()).toBe(false)
  })

  it('offers the country of an address that is in neither group', async () => {
    const { wrapper } = editor({ ...refuel, country: { code: 'US', source: 'address' } })
    await openForm(wrapper)
    const items = select(wrapper).props('items') as { value?: string }[]
    expect(items.map((i) => i.value)).toContain('US')
  })

  it('chooses a country by its first letters, never the heading above it', async () => {
    const { wrapper } = editor()
    await openForm(wrapper)
    const type = async (key: string) => {
      document.activeElement?.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }))
      await flushPromises()
      return select(wrapper).props('modelValue') as string
    }
    // As "Average price known" and "No average price" begin.
    expect(await type('a')).toBe('AT')
    const later = performance.now() + 5000 // another word
    const now = vi.spyOn(performance, 'now').mockReturnValue(later)
    expect(await type('n')).toBe('NL')
    expect(await type('o')).toBe('MK')
    now.mockRestore()
  })

  it('shows the heading of each group in the list', async () => {
    const { wrapper } = editor()
    await openForm(wrapper)
    await wrapper.find('.v-select .v-field').trigger('mousedown')
    await flushPromises()
    expect(document.querySelector('.v-list-subheader')?.textContent).toBe('Average price known')
  })

  it('waits for a save before it closes, or takes another choice', async () => {
    let answer: (r: Refuel) => void = () => {}
    api.setRefuelCountry.mockReturnValue(new Promise<Refuel>((resolve) => (answer = resolve)))
    const { wrapper } = editor(entered)
    await openForm(wrapper)
    await submit(wrapper)
    expect(select(wrapper).props('readonly')).toBe(true)
    for (const button of ['.toggle', '.cancel', '.own'])
      expect(wrapper.find(button).attributes('disabled')).toBeDefined()
    // The button pressed keeps the focus.
    expect(wrapper.find('.save').attributes('disabled')).toBeUndefined()
    await submit(wrapper)
    expect(api.setRefuelCountry).toHaveBeenCalledTimes(1)
    answer(entered)
    await flushPromises()
    expect(wrapper.find('form').exists()).toBe(false)
    expect(document.activeElement).toBe(toggle(wrapper).element)
  })

  it('waits for the own country too, and is left again once it failed', async () => {
    let refuse: (e: ApiError) => void = () => {}
    api.deleteRefuelCountry.mockReturnValue(new Promise((_, reject) => (refuse = reject)))
    const { wrapper } = editor(entered)
    await openForm(wrapper)
    await wrapper.find('.own').trigger('click')
    await flushPromises()
    expect(select(wrapper).props('readonly')).toBe(true)
    for (const button of ['.toggle', '.cancel', '.save'])
      expect(wrapper.find(button).attributes('disabled')).toBeDefined()
    expect(wrapper.find('.own').attributes('disabled')).toBeUndefined()
    refuse(new ApiError(500, 'internal', ''))
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.find('.error-summary').element)
    expect(select(wrapper).props('readonly')).toBe(false)
    await wrapper.find('.cancel').trigger('click')
    await flushPromises()
    expect(wrapper.find('form').exists()).toBe(false)
  })

  it('saves the country chosen, refreshes, and says so on the button', async () => {
    api.setRefuelCountry.mockResolvedValue(entered)
    const { wrapper, invalidate } = editor()
    await openForm(wrapper)
    select(wrapper).vm.$emit('update:modelValue', 'LU')
    await submit(wrapper)
    expect(api.setRefuelCountry).toHaveBeenCalledWith('v1', id, 'LU')
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['refuels'] })
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['stats'] })
    expect(wrapper.find('form').exists()).toBe(false)
    expect(wrapper.find('[role="status"]').text()).toBe('Country saved.')
    expect(document.activeElement).toBe(toggle(wrapper).element)
  })

  it('gives a corrected refuel back its own country', async () => {
    api.deleteRefuelCountry.mockResolvedValue(undefined)
    const { wrapper, invalidate } = editor(entered)
    await openForm(wrapper)
    await wrapper.find('.own').trigger('click')
    await flushPromises()
    expect(api.deleteRefuelCountry).toHaveBeenCalledWith('v1', id)
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['refuels'] })
    expect(wrapper.find('[role="status"]').text()).toBe('The refuel has its own country again.')
    expect(document.activeElement).toBe(toggle(wrapper).element)
  })

  it('cancels back to its button, and sends nothing without a country', async () => {
    const { wrapper } = editor({ ...refuel, country: null })
    expect(toggle(wrapper).text()).toBe('Choose the country')
    await openForm(wrapper)
    expect(wrapper.find('.save').attributes('disabled')).toBeDefined()
    await submit(wrapper)
    await wrapper.find('.cancel').trigger('click')
    await flushPromises()
    expect(api.setRefuelCountry).not.toHaveBeenCalled()
    expect(wrapper.find('form').exists()).toBe(false)
    expect(document.activeElement).toBe(toggle(wrapper).element)
  })

  it.each([
    [new ApiError(404, 'not_found', ''), 'This refuel no longer exists'],
    [new ApiError(0, 'network', ''), 'Runsten cannot be reached.'],
    [new ApiError(500, 'internal', ''), 'Something went wrong.'],
  ])('explains %o, and focuses it', async (error, text) => {
    api.setRefuelCountry.mockRejectedValue(error)
    const { wrapper } = editor()
    await openForm(wrapper)
    await submit(wrapper)
    expect(wrapper.find('.error-summary').text()).toContain(text)
    expect(document.activeElement).toBe(wrapper.find('.error-summary').element)
    select(wrapper).vm.$emit('update:modelValue', 'LU')
    await flushPromises()
    expect(wrapper.find('.error-summary').exists()).toBe(false)
  })

  it('tells a failure to give it back', async () => {
    api.deleteRefuelCountry.mockRejectedValue(new ApiError(500, 'internal', ''))
    const { wrapper } = editor(entered)
    await openForm(wrapper)
    await wrapper.find('.own').trigger('click')
    await flushPromises()
    expect(wrapper.find('.error-summary').text()).toContain('The country could not be saved')
  })
})
