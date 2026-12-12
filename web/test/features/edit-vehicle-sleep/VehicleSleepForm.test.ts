import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Vehicle } from '@/entities/vehicle'
import { VehicleSleepForm } from '@/features/edit-vehicle-sleep'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import sleepy from '@fixtures/vehicle-sleep.json'
import { mountWith } from '@test/utils'

const api = vi.hoisted(() => ({ setVehicleSleep: vi.fn() }))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  ...api,
}))

beforeEach(() => {
  api.setVehicleSleep.mockReset()
  i18n.global.locale.value = 'en'
})
// Mounted in the document, for the focus.
const mounted: VueWrapper[] = []
afterEach(() => {
  mounted.splice(0).forEach((w) => w.unmount())
})

const custom = sleepy as Vehicle
const defaultTesla: Vehicle = { ...custom, idle_before_sleep_minutes: null }

function form(vehicle: Vehicle) {
  const m = mountWith(VehicleSleepForm, { props: { vehicle }, attachTo: document.body })
  mounted.push(m.wrapper)
  return m.wrapper
}
const input = (w: VueWrapper) => w.find<HTMLInputElement>('input')
async function type(w: VueWrapper, text: string) {
  await input(w).setValue(text)
  await flushPromises()
}
async function save(w: VueWrapper) {
  const button = w.find<HTMLButtonElement>('button.save')
  button.element.focus()
  await w.find('form').trigger('submit')
  await flushPromises()
  return button.element
}

describe('VehicleSleepForm', () => {
  it('is a tile with its heading, hint, and current value', () => {
    const w = form(custom)
    expect(w.find('h3').text()).toBe('Sleep')
    expect(input(w).element.value).toBe('10')
    const hint = w.find(`#${input(w).attributes('aria-describedby')?.split(' ')[0]}`)
    expect(hint.text()).toContain('3 to 30')
  })

  it('sends whole minutes and keeps the focus on the button', async () => {
    api.setVehicleSleep.mockResolvedValue(custom)
    const w = form(defaultTesla)
    expect(input(w).element.value).toBe('')
    await type(w, ' 10 ')
    const button = await save(w)
    expect(api.setVehicleSleep).toHaveBeenCalledWith(defaultTesla.id, {
      idle_before_sleep_minutes: 10,
    })
    expect(input(w).element.value).toBe('10')
    expect(w.find('[role="status"]').text()).toBe('Idle time saved.')
    expect(document.activeElement).toBe(button)
    await type(w, '12')
    expect(w.find('[role="status"]').text()).toBe('')
  })

  it('resets to default when emptied', async () => {
    api.setVehicleSleep.mockResolvedValue(defaultTesla)
    const w = form(custom)
    await type(w, ' ')
    await save(w)
    expect(api.setVehicleSleep).toHaveBeenCalledWith(custom.id, {
      idle_before_sleep_minutes: null,
    })
    expect(w.find('[role="status"]').text()).toBe('Idle time reset to default.')
  })

  it('resets to default by its button, shown only when set', async () => {
    const without = form(defaultTesla)
    expect(without.find('button.reset').exists()).toBe(false)
    without.unmount()
    api.setVehicleSleep.mockResolvedValue(defaultTesla)
    const w = form(custom)
    expect(w.find('button.reset').text()).toBe('Use default')
    await w.find('button.reset').trigger('click')
    await flushPromises()
    expect(api.setVehicleSleep).toHaveBeenCalledWith(custom.id, {
      idle_before_sleep_minutes: null,
    })
    expect(input(w).element.value).toBe('')
    expect(w.find('[role="status"]').text()).toBe('Idle time reset to default.')
    expect(document.activeElement).toBe(input(w).element)
  })

  it('refuses a value out of range, in a summary that leads to the field', async () => {
    const w = form(defaultTesla)
    await type(w, '45')
    await save(w)
    expect(api.setVehicleSleep).not.toHaveBeenCalled()
    const summary = w.find('.error-summary')
    expect(document.activeElement).toBe(summary.element)
    expect(summary.text()).toContain('The sleep setting could not be saved')
    expect(summary.find('li').text()).toBe('Between 3 and 30 minutes.')
    expect(input(w).attributes('aria-invalid')).toBe('true')
    await summary.find('a').trigger('click')
    expect(document.activeElement).toBe(input(w).element)
    await type(w, '15')
    expect(w.find('.error-summary').exists()).toBe(false)
  })

  it('refuses a non-integer value', async () => {
    const w = form(defaultTesla)
    await type(w, '5.5')
    await save(w)
    expect(api.setVehicleSleep).not.toHaveBeenCalled()
    expect(w.find('.error-summary li').text()).toBe('Enter a whole number of minutes.')
  })

  it('keeps an edit made while the save runs, and still tells its failure', async () => {
    let fail: (e: unknown) => void = () => {}
    api.setVehicleSleep.mockReturnValue(new Promise((_, reject) => (fail = reject)))
    const w = form(defaultTesla)
    await type(w, '10')
    await w.find('form').trigger('submit')
    await type(w, '15')
    fail(new ApiError(500, 'internal', ''))
    await flushPromises()
    expect(input(w).element.value).toBe('15')
    expect(w.find('.error-summary li').text()).toBe('Something went wrong. Try again later.')
  })

  it('keeps an edit made while the save runs, when it succeeds', async () => {
    let done: (v: unknown) => void = () => {}
    api.setVehicleSleep.mockReturnValue(new Promise((resolve) => (done = resolve)))
    const w = form(defaultTesla)
    await type(w, '10')
    await w.find('form').trigger('submit')
    await type(w, '15')
    done(custom)
    await flushPromises()
    expect(input(w).element.value).toBe('15')
    expect(w.find('[role="status"]').text()).toBe('Idle time saved.')
  })

  it('ignores overlapping submit and reset while a save is pending', async () => {
    let done: (v: unknown) => void = () => {}
    api.setVehicleSleep.mockReturnValue(new Promise((resolve) => (done = resolve)))
    const w = form(custom)
    await type(w, '15')
    await w.find('form').trigger('submit')
    await w.find('form').trigger('submit')
    await w.find('button.reset').trigger('click')
    expect(api.setVehicleSleep).toHaveBeenCalledTimes(1)
    expect(api.setVehicleSleep).toHaveBeenCalledWith(custom.id, { idle_before_sleep_minutes: 15 })
    done({ ...custom, idle_before_sleep_minutes: 15 })
    await flushPromises()
  })

  it.each([
    [
      new ApiError(400, 'invalid_body', 'body.idle_before_sleep_minutes: must be >= 3'),
      'Runsten refused the setting: body.idle_before_sleep_minutes: must be >= 3',
    ],
    [new ApiError(404, 'not_found', ''), 'This vehicle no longer exists.'],
    [new ApiError(0, 'network', ''), 'Runsten cannot be reached. Try again in a moment.'],
    [new ApiError(500, 'internal', ''), 'Something went wrong. Try again later.'],
  ])('tells a refusal, %o, in the summary', async (error, text) => {
    api.setVehicleSleep.mockRejectedValue(error)
    const w = form(defaultTesla)
    await type(w, '10')
    await save(w)
    const summary = w.find('.error-summary')
    expect(summary.find('li').text()).toBe(text)
    expect(document.activeElement).toBe(summary.element)
    expect(w.find('[role="status"]').text()).toBe('')
  })
})
