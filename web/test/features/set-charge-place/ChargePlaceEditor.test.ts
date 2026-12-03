import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Charge } from '@/entities/charge'
import { ChargePlaceEditor } from '@/features/set-charge-place'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import charge from '@fixtures/charge.json'
import places from '@fixtures/places.json'
import { mountWith } from '@test/utils'

const api = vi.hoisted(() => ({ setChargePlace: vi.fn(), deleteChargePlace: vi.fn() }))
vi.mock('@/entities/charge', async (original) => ({
  ...(await original<typeof import('@/entities/charge')>()),
  ...api,
}))
const { fetchPlaces } = vi.hoisted(() => ({ fetchPlaces: vi.fn() }))
vi.mock('@/entities/place', async (original) => ({
  ...(await original<typeof import('@/entities/place')>()),
  fetchPlaces,
}))

const [home, work] = places.items
let wrapper: VueWrapper | undefined

beforeEach(() => {
  for (const f of [...Object.values(api), fetchPlaces]) f.mockReset()
  fetchPlaces.mockResolvedValue(places.items)
  i18n.global.locale.value = 'en'
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  document.body.innerHTML = ''
})

async function editor(c: unknown = charge) {
  wrapper = mountWith(ChargePlaceEditor, {
    props: { vehicle: 'v1', charge: c as Charge },
    attachTo: document.body,
  }).wrapper
  await flushPromises()
  return wrapper
}

const w = () => {
  if (!wrapper) throw new Error('not mounted')
  return wrapper
}
const toggle = () => w().find<HTMLButtonElement>('.toggle')
const status = () => w().find('[role="status"]').text()
async function open() {
  await toggle().trigger('click')
  await flushPromises()
}
async function options() {
  await w().find('.place .v-field').trigger('mousedown')
  await flushPromises()
  return [...document.querySelectorAll('.v-overlay .v-list-item-title')].map((e) => e.textContent)
}
async function choose(title: string) {
  await options()
  const item = [...document.querySelectorAll<HTMLElement>('.v-overlay .v-list-item')].find((e) =>
    e.textContent?.includes(title),
  )
  item?.click()
  await flushPromises()
}
async function submit() {
  await w().find('form').trigger('submit')
  await flushPromises()
}

describe('ChargePlaceEditor', () => {
  it('offers the places by name, then outside every place, from the charge’s own', async () => {
    await editor()
    expect(toggle().text()).toBe('Change the place')
    expect(toggle().attributes('aria-expanded')).toBe('false')
    expect(w().find('.remove-place').exists()).toBe(false)
    await open()
    expect(toggle().attributes('aria-expanded')).toBe('true')
    expect(toggle().attributes('aria-controls')).toBe('charge-place-form')
    expect(w().find('.place').text()).toContain(home?.name)
    expect(await options()).toEqual([home?.name, 'Work', 'Outside any place'])
  })

  it('sets the charge at the place chosen, or outside, and says so', async () => {
    api.setChargePlace.mockResolvedValue({ ...charge, place: work, place_origin: 'hand' })
    await editor()
    await open()
    await choose('Work')
    await submit()
    expect(api.setChargePlace).toHaveBeenCalledWith('v1', charge.id, work?.id)
    expect(w().find('form').exists()).toBe(false)
    expect(document.activeElement).toBe(toggle().element)
    expect(status()).toBe('Place saved.')
    await open()
    await choose('Outside any place')
    await submit()
    expect(api.setChargePlace).toHaveBeenLastCalledWith('v1', charge.id, null)
  })

  it('gives the charge back to its position', async () => {
    api.deleteChargePlace.mockResolvedValue(undefined)
    await editor({ ...charge, place: null, place_origin: 'hand' })
    await open()
    expect(w().find('.place').text()).toContain('Outside any place')
    await toggle().trigger('click') // closed again
    await flushPromises()
    await w().find('.remove-place').trigger('click')
    await flushPromises()
    expect(api.deleteChargePlace).toHaveBeenCalledWith('v1', charge.id)
    expect(status()).toBe('Chosen place removed.')
  })

  it('says why the place was not saved', async () => {
    api.setChargePlace.mockRejectedValue(new ApiError(404, 'not_found', 'no such place'))
    await editor()
    await open()
    await submit()
    expect(w().find('.place-error').text()).toBe(
      'This charge or this place no longer exists. Go back to the list.',
    )
    expect(w().find('form').exists()).toBe(true)
  })

  it('says the places were not read, and reads them again', async () => {
    fetchPlaces.mockRejectedValueOnce(new ApiError(503, 'unavailable', 'down'))
    await editor()
    await open()
    expect(w().find('.places-error').text()).toContain('Your places could not be read.')
    expect(await options()).toEqual(['Outside any place'])
    await w().find('.read-places').trigger('click')
    await flushPromises()
    expect(w().find('.places-error').exists()).toBe(false)
    expect(await options()).toEqual([home?.name, 'Work', 'Outside any place'])
  })

  it('opens no form while the chosen place is being removed', async () => {
    let done = () => {}
    api.deleteChargePlace.mockReturnValue(new Promise<void>((r) => (done = r)))
    await editor({ ...charge, place_origin: 'hand' })
    await w().find('.remove-place').trigger('click')
    await flushPromises()
    expect(toggle().attributes('disabled')).toBeDefined()
    done()
    await flushPromises()
    expect(toggle().attributes('disabled')).toBeUndefined()
  })

  it('offers no removal while a place is being saved', async () => {
    let done: (value: unknown) => void = () => {}
    api.setChargePlace.mockReturnValue(new Promise((r) => (done = r)))
    await editor({ ...charge, place_origin: 'hand' })
    await open()
    await choose('Work')
    await submit()
    await choose('Outside any place') // a new choice while it saves
    await w().find('.cancel').trigger('click')
    await flushPromises()
    expect(w().find('.remove-place').attributes('disabled')).toBeDefined()
    await open() // reopened and closed again while it saves
    await w().find('.cancel').trigger('click')
    await flushPromises()
    expect(w().find('.remove-place').attributes('disabled')).toBeDefined()
    done({ ...charge, place: work, place_origin: 'hand' })
    await flushPromises()
    expect(w().find('.remove-place').attributes('disabled')).toBeUndefined()
  })
})
