import { reactive } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { beforeEach, expect, it, vi } from 'vitest'
import {
  ChargeMeasurements,
  MeasurementSources,
  UnassignedMeasurements,
} from '@/features/manage-measurements'
import { mountWith } from '@test/utils'
import charge from '@fixtures/charge.json'

const { editMeasurement, fetchMeasurementSources, fetchUnassigned } = vi.hoisted(() => ({
  editMeasurement: vi.fn(),
  fetchUnassigned: vi.fn(),
  fetchMeasurementSources: vi.fn(),
}))
vi.mock('@/entities/charge', async (original) => ({
  ...(await original<typeof import('@/entities/charge')>()),
  editMeasurement,
  fetchUnassigned,
  fetchMeasurementSources,
}))
beforeEach(() => {
  editMeasurement.mockReset().mockResolvedValue(undefined)
  fetchUnassigned.mockReset()
})
const origin = {
  source: 'evcc',
  instance: 'garage',
  key: '42',
  charger: 'Wallbox',
  coverage: 'complete',
  method: 'session',
  resolution_kwh: 0.01,
  started_at: charge.start.before,
  ended_at: charge.end.after,
}
const option = {
  id: 'one',
  kwh: 28.12,
  origin,
  chosen: false,
  selectable: true,
  confirmation_required: false,
}
const manual = { ...option, id: 'two', origin: { ...origin, method: 'manual' } }
function mountEditor(measurements: (typeof option)[] = [], reason = 'none') {
  const energy = { ...charge.energy, measurements, measurement_reason: reason, battery: null }
  return mountWith(ChargeMeasurements, {
    props: { vehicle: 'car', charge: { ...charge, cost: null, place: null, energy } },
  }).wrapper
}
it('enters just the charger total and its precision, with no price, place or battery gain', async () => {
  const w = mountEditor()
  await w.get('input').setValue('-1')
  await w.get('form').trigger('submit')
  expect(editMeasurement).not.toHaveBeenCalled()
  expect(w.text()).toContain('non-negative')
  await w.get('input').setValue('30,120')
  await w.get('form').trigger('submit')
  await flushPromises()
  expect(editMeasurement).toHaveBeenCalledWith('car', charge.id, {
    action: 'save',
    id: '',
    place: '',
    started_after: charge.start.after,
    ended_before: charge.end.before,
    kwh: 30.12,
    resolution_kwh: 0.001,
  })
  expect(w.text()).toContain('Readings updated')
})
it('keeps the delivered total visible when only the supply differs', () => {
  const energy = {
    ...charge.energy,
    measurement: null,
    measurement_reason: 'conflict',
    measurements: [option, manual],
    charger: { source: 'external', kwh: 28.12 },
  }
  const w = mountWith(ChargeMeasurements, {
    props: { vehicle: 'car', charge: { ...charge, cost: null, energy } },
  }).wrapper
  expect(w.text()).toContain('The readings agree on 28.12')
  expect(w.text()).not.toContain('The totals disagree')
})
it('shows competing totals, corrects and removes only the manual reading', async () => {
  const w = mountEditor([option, manual], 'conflict')
  expect(w.text()).toContain('The totals disagree')
  expect(w.text()).toContain('Wallbox')
  expect(w.text()).toContain('28 Sept')
  expect(w.get('input').element.value).toBe('28.12')
  await w.get('input').setValue('25')
  await w.get('form').trigger('submit')
  await flushPromises()
  expect(editMeasurement).toHaveBeenCalledWith(
    'car',
    charge.id,
    expect.objectContaining({ action: 'save', kwh: 25 }),
  )
  const remove = w.findAll('button').filter((b) => b.text() === 'Remove reading')
  expect(remove).toHaveLength(1)
  await remove[0]?.trigger('click')
  await flushPromises()
  expect(editMeasurement).toHaveBeenLastCalledWith(
    'car',
    charge.id,
    expect.objectContaining({ action: 'remove', id: 'two' }),
  )
})
it('hides the choice for a single usable total, even alongside a partial reading', () => {
  for (const readings of [[option], [manual], [manual, { ...option, selectable: false }]]) {
    expect(mountEditor(readings, 'matched').text()).not.toContain('Use this reading')
  }
})
it('can still assign one ambiguous session to this charge', async () => {
  const w = mountEditor([option], 'ambiguous')
  const button = w.get('[role="group"] button')
  expect(button.text()).toBe('Confirm for this charge')
  await button.trigger('click')
  await flushPromises()
  expect(editMeasurement).toHaveBeenCalledWith(
    'car',
    charge.id,
    expect.objectContaining({ action: 'choose' }),
  )
})
it.each([
  ['choose', option, 'Use this reading'],
  ['undo', { ...option, chosen: true }, 'Undo choice'],
  ['confirm', { ...manual, confirmation_required: true }, 'Confirm for this charge'],
] as const)(
  'sends an explicit %s for the displayed candidate',
  async (action, candidate, label) => {
    const w = mountEditor(action === 'choose' ? [candidate, manual] : [candidate])
    const b = w.get('[role="group"] button')
    expect(b.text()).toBe(label)
    await b.trigger('click')
    await flushPromises()
    expect(editMeasurement).toHaveBeenCalledWith(
      'car',
      charge.id,
      expect.objectContaining({ action, id: candidate.id, kwh: null, resolution_kwh: null }),
    )
  },
)
it('shows partial sessions without allowing them to be chosen', () => {
  const w = mountEditor([
    { ...option, selectable: false, origin: { ...origin, coverage: 'partial' } },
  ])
  expect(w.text()).toContain('Partial')
  expect(w.find('[role="group"] button').exists()).toBe(false)
})
it('keeps the typed value on failure', async () => {
  editMeasurement.mockRejectedValue(new Error())
  const w = mountEditor()
  await w.get('input').setValue('5')
  await w.get('form').trigger('submit')
  await flushPromises()
  expect(w.get('input').element.value).toBe('5')
  expect(w.get('.v-alert').text()).toContain('Refresh')
})
it('reads unassigned sessions on demand and continues after an empty batch', async () => {
  fetchUnassigned
    .mockResolvedValueOnce({ items: [], next: 'cursor' })
    .mockResolvedValueOnce({ items: [option], next: '' })
  const { wrapper: w } = mountWith(UnassignedMeasurements)
  expect(fetchUnassigned).not.toHaveBeenCalled()
  await w.get('button').trigger('click')
  await flushPromises()
  await w.get('#unassigned button').trigger('click')
  await flushPromises()
  expect(fetchUnassigned).toHaveBeenLastCalledWith('cursor')
  expect(w.text()).toContain('evcc')
  expect(w.text()).toContain('Complete')
})

it('focuses errors, revalidates the draft and keeps the submit button focused during a write', async () => {
  const { wrapper: w } = mountWith(ChargeMeasurements, {
    attachTo: document.body,
    props: { charge, vehicle: 'car' },
  })
  const input = w.get('input')
  await input.setValue('-1')
  await w.get('form').trigger('submit')
  await flushPromises()
  expect(document.activeElement).toBe(w.get('.error-summary').element)
  expect(input.attributes('aria-invalid')).toBe('true')
  await w.get('.error-summary a').trigger('click')
  expect(document.activeElement).toBe(input.element)
  await input.setValue('-2')
  expect(input.attributes('aria-invalid')).toBe('true')
  await input.setValue('3.20')
  expect(w.find('.error-summary').exists()).toBe(false)
  let rejectSave: (reason: Error) => void = () => {
    throw new Error('Save has not started')
  }
  editMeasurement.mockReturnValueOnce(
    new Promise((_, reject) => {
      rejectSave = reject
    }),
  )
  const submit = w.get('button[type="submit"]')
  ;(submit.element as HTMLButtonElement).focus()
  await w.get('form').trigger('submit')
  await flushPromises()
  expect(submit.attributes('disabled')).toBeUndefined()
  expect(document.activeElement).toBe(submit.element)
  await w.get('form').trigger('submit')
  expect(editMeasurement).toHaveBeenCalledTimes(1)
  rejectSave(new Error())
  await flushPromises()
  expect(document.activeElement).toBe(w.get('.error-summary').element)
  w.unmount()
})

it('offers both confirmation and undo for a changed choice', () => {
  const w = mountEditor([{ ...option, chosen: true, confirmation_required: true }], 'confirmation')
  expect(w.text()).toContain('Undo choice')
  expect(w.text()).toContain('Confirm for this charge')
})

it('keeps focus on Load more until the last batch, then returns it to the disclosure', async () => {
  let finish: (value: unknown) => void = () => {
    throw new Error('Fetch has not started')
  }
  fetchUnassigned.mockResolvedValueOnce({ items: [], next: 'cursor' }).mockReturnValueOnce(
    new Promise((resolve) => {
      finish = resolve
    }),
  )
  const { wrapper: w } = mountWith(UnassignedMeasurements, { attachTo: document.body })
  const toggle = w.get('button')
  await toggle.trigger('click')
  await flushPromises()
  const more = w.get('#unassigned button')
  ;(more.element as HTMLButtonElement).focus()
  await more.trigger('click')
  await flushPromises()
  expect(document.activeElement).toBe(more.element)
  await more.trigger('click')
  expect(fetchUnassigned).toHaveBeenCalledTimes(2)
  finish({ items: [option], next: '' })
  await flushPromises()
  expect(document.activeElement).toBe(toggle.element)
  w.unmount()
})

it('hides installation identifiers and keeps conflicting readings behind a disclosure', async () => {
  const secret = {
    ...origin,
    charger: 'sensor.garage',
    source: 'unknown_private',
    instance: 'secret',
    key: 'private_session',
  }
  const w = mountEditor([{ ...option, origin: secret }, manual], 'conflict')
  const button = w.get('button[aria-expanded]')
  expect(button.attributes('aria-expanded')).toBe('false')
  expect(w.get('[role="group"]').attributes('style')).toContain('display: none')
  await button.trigger('click')
  expect(button.attributes('aria-expanded')).toBe('true')
  expect(w.text()).toContain('Charger → Integration → Runsten')
  expect(w.html()).not.toMatch(/sensor.garage|unknown_private|secret|private_session/)
})
it('loads observed paths on demand and distinguishes stale sessions from missing receipt times', async () => {
  const item = {
    place: 'Home',
    place_id: 'p',
    number: 1,
    charger: 'Zappi',
    vehicle: 'v',
    ended_at: '2020-01-01T12:00:00Z',
    received_at: null,
    coverage: 'partial',
  }
  fetchMeasurementSources.mockResolvedValueOnce({
    items: [
      { ...item, via: 'evcc' },
      { ...item, via: 'Home Assistant' },
    ],
  })
  const { wrapper: w } = mountWith(MeasurementSources, {
    props: { labels: new Map([['v', 'Family car']]) },
  })
  expect(fetchMeasurementSources).not.toHaveBeenCalled()
  w.get('details').element.setAttribute('open', '')
  await w.get('details').trigger('toggle')
  await flushPromises()
  expect(w.findAll('h4')).toHaveLength(1)
  for (const label of [
    'Home · Zappi 1',
    'Family car',
    'Home Assistant',
    'evcc',
    'Partial',
    'Update time unknown',
    'No session in the last 30 days',
  ])
    expect(w.text()).toContain(label)
})

it.each([false, true])('restores visible focus after undo with expanded=%s', async (expanded) => {
  const other = { ...option, id: 'two', origin: { ...origin, source: 'ha' } }
  const chosen = reactive({
    ...charge,
    energy: {
      ...charge.energy,
      measurement: origin,
      measurement_reason: 'chosen',
      measurements: [{ ...option, chosen: true }, other],
    },
  })
  const { wrapper: w } = mountWith(ChargeMeasurements, {
    attachTo: document.body,
    props: { vehicle: 'car', charge: chosen },
  })
  const toggle = w.get('button[aria-expanded]')
  if (expanded) await toggle.trigger('click')
  const undo = w.get('[aria-labelledby="reading-one"] button')
  expect(undo.text()).toBe('Undo choice')
  ;(undo.element as HTMLButtonElement).focus()
  editMeasurement.mockImplementationOnce(async () => {
    Object.assign(chosen.energy, {
      measurement: null,
      measurement_reason: 'conflict',
      measurements: [option, other],
    })
  })
  await undo.trigger('click')
  await flushPromises()
  expect(document.activeElement).toBe(
    expanded ? w.get('[aria-labelledby="reading-one"] button').element : toggle.element,
  )
  w.unmount()
})
