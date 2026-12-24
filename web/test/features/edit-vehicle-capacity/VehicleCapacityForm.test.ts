import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { shallowReactive } from 'vue'
import type { Vehicle } from '@/entities/vehicle'
import { VehicleCapacityForm } from '@/features/edit-vehicle-capacity'
import { i18n } from '@/shared/i18n'
import sleepy from '@fixtures/vehicle-sleep.json'
import { mountWith } from '@test/utils'

const api = vi.hoisted(() => ({ setCapacityWhenNew: vi.fn() }))
vi.mock('@/entities/vehicle', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle')>()),
  ...api,
}))

beforeEach(() => {
  api.setCapacityWhenNew.mockReset()
  i18n.global.locale.value = 'en'
})
// Mounted in the document, for the focus.
const mounted: VueWrapper[] = []
afterEach(() => {
  mounted.splice(0).forEach((w) => w.unmount())
})

const custom = { ...sleepy, capacity_when_new_kwh: 76.5 } as Vehicle

function form(vehicle: Vehicle) {
  const props = shallowReactive<Record<string, Vehicle>>({ vehicle })
  const m = mountWith(VehicleCapacityForm, { props, attachTo: document.body })
  mounted.push(m.wrapper)
  return Object.assign(m.wrapper, {
    async refetch(vehicle: Vehicle) {
      props.vehicle = vehicle
      await flushPromises()
    },
  })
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

describe('VehicleCapacityForm', () => {
  it('follows saved changes until edited and resumes after saving', async () => {
    const w = form({ ...custom, capacity_when_new_kwh: null })
    await w.refetch(custom)
    expect(input(w).element.value).toBe('76.5')
    await type(w, '77,5')
    await w.refetch({ ...custom, capacity_when_new_kwh: 80 })
    expect(input(w).element.value).toBe('77,5')
    api.setCapacityWhenNew.mockResolvedValue({ ...custom, capacity_when_new_kwh: 77.5 })
    await save(w)
    await w.refetch({ ...custom, capacity_when_new_kwh: null })
    expect(input(w).element.value).toBe('')
  })
  it('accepts decimals with a comma or a point and clears a blank value', async () => {
    const w = form(custom)
    expect(input(w).element.value).toBe('76.5')
    for (const [text, kwh] of [
      ['75,3', 75.3],
      ['78.4', 78.4],
      [' ', null],
    ] as const) {
      api.setCapacityWhenNew.mockResolvedValue({ ...custom, capacity_when_new_kwh: kwh })
      await type(w, text)
      await save(w)
      expect(api.setCapacityWhenNew).toHaveBeenLastCalledWith(custom.id, kwh)
      expect(w.find('[role=status]').text()).toContain('saved')
    }
  })
  it('rejects invalid numbers and can reset an invalid draft', async () => {
    const w = form(custom)
    for (const text of ['0', '-1', '1,2.3', '75kWh']) {
      await type(w, text)
      await save(w)
      expect(input(w).attributes('aria-invalid')).toBe('true')
    }
    expect(api.setCapacityWhenNew).not.toHaveBeenCalled()
    api.setCapacityWhenNew.mockResolvedValue({ ...custom, capacity_when_new_kwh: null })
    await w.get('button.reset').trigger('click')
    await w.refetch({ ...custom, capacity_when_new_kwh: null })
    await flushPromises()
    expect(api.setCapacityWhenNew).toHaveBeenCalledWith(custom.id, null)
    expect(input(w).element.value).toBe('')
    expect(document.activeElement).toBe(input(w).element)
    expect(w.find('[role=status]').text()).toContain('saved')
  })
  it('keeps the draft on failure', async () => {
    const w = form({ ...custom, capacity_when_new_kwh: null })
    expect(w.find('button.reset').exists()).toBe(false)
    api.setCapacityWhenNew.mockRejectedValue(new Error('offline'))
    await type(w, '76')
    await save(w)
    await w.refetch(custom)
    expect(w.text()).toContain('Could not save')
    expect(input(w).element.value).toBe('76')
  })
})
