import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MeterReadings } from '@/features/manage-meter-readings'
import { ApiError } from '@/shared/api'
import { mountWith } from '@test/utils'

const { fetchMeterReadings, addMeterReading, deleteMeterReading } = vi.hoisted(() => ({
  fetchMeterReadings: vi.fn(),
  addMeterReading: vi.fn(),
  deleteMeterReading: vi.fn(),
}))
vi.mock('@/entities/place', async (original) => ({
  ...(await original<typeof import('@/entities/place')>()),
  fetchMeterReadings,
  addMeterReading,
  deleteMeterReading,
}))

const place = '5e1f0000-0000-4000-8000-000000000001'
const days = { from: '2026-11-01', to: '2026-11-30' }
const readings = [
  { id: 'a', read_at: '2026-11-01T08:00:00Z', index_kwh: 1000 },
  { id: 'b', read_at: '2026-12-01T08:30:00Z', index_kwh: 1234.5 },
]

beforeEach(() => {
  fetchMeterReadings.mockReset().mockResolvedValue(readings)
  addMeterReading.mockReset()
  deleteMeterReading.mockReset().mockResolvedValue(undefined)
})

async function mounted() {
  const { wrapper, queryClient } = mountWith(MeterReadings, {
    props: { place, days },
    attachTo: document.body,
  })
  await flushPromises()
  return { w: wrapper, queryClient }
}

describe('MeterReadings', () => {
  it("lists the place's readings, the newest first, and names the period's bounds", async () => {
    const { w } = await mounted()
    expect(fetchMeterReadings).toHaveBeenCalledWith(place)
    expect(w.find('.intro').text()).toContain(
      'near the start (1 Nov 2026) and the end (30 Nov 2026)',
    )
    const rows = w
      .findAll('tbody tr')
      .map((r) => r.findAll('td').map((c) => c.text().replace(/\s+/g, ' ')))
    expect(rows.map((r) => r.slice(0, 2))).toEqual([
      ['1 Dec 2026 08:30', '1,234.5 kWh'],
      ['1 Nov 2026 08:00', '1,000 kWh'],
    ])
    expect(w.find('.delete').attributes('aria-label')).toBe(
      'Delete the reading of 1 Dec 2026 08:30',
    )
  })

  it('says when there is none, and when they cannot be read', async () => {
    fetchMeterReadings.mockResolvedValue([])
    let { w } = await mounted()
    expect(w.find('.none').text()).toBe('No reading yet.')
    fetchMeterReadings.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    ;({ w } = await mounted())
    expect(w.find('.v-alert').text()).toBe(
      'The readings could not be loaded. Try again in a moment.',
    )
  })

  it('checks the date and the index before adding a reading, then refreshes the statements', async () => {
    const { w, queryClient } = await mounted()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    await w.find('form.add').trigger('submit')
    expect(addMeterReading).not.toHaveBeenCalled()
    expect(w.find('.day').text()).toContain('Enter the date of the reading.')
    expect(w.find('.index').text()).toContain('Enter the index in kWh')
    await flushPromises()
    const summary = w.find('.error-summary')
    expect(summary.find('h2').text()).toBe('The reading could not be added')
    expect(summary.findAll('li a').map((a) => a.attributes('href'))).toEqual([
      '#meter-day',
      '#meter-index',
    ])
    expect(document.activeElement).toBe(summary.element)

    addMeterReading.mockResolvedValue(readings[0])
    await w.find('.day input').setValue('2026-12-01')
    await w.find('.time input').setValue('09:30')
    await w.find('.index input').setValue('1234,5')
    await w.find('form.add').trigger('submit')
    await flushPromises()
    expect(addMeterReading).toHaveBeenCalledWith(place, {
      read_at: new Date(2026, 11, 1, 9, 30).toISOString(),
      index_kwh: 1234.5,
    })
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['meter-readings', place] })
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['charges', 'statement'] })
    expect((w.find('.index input').element as HTMLInputElement).value).toBe('')
    expect(w.find('[role="status"]').text()).toBe('Reading added.')
  })

  it('tells a reading already there, and deletes one', async () => {
    const { w } = await mounted()
    addMeterReading.mockRejectedValue(new ApiError(409, 'reading_taken', 'taken'))
    await w.find('.day input').setValue('2026-12-01')
    await w.find('.index input').setValue('5')
    await w.find('form.add').trigger('submit')
    await flushPromises()
    expect(w.find('.error-summary li').text()).toBe('The meter already has a reading at that time.')

    await w.find('.delete').trigger('click')
    await flushPromises()
    expect(deleteMeterReading).toHaveBeenCalledWith(place, 'b')
    expect(w.find('[role="status"]').text()).toBe('Reading of 1 Dec 2026 08:30 deleted.')
  })

  it.each([
    ['too_many_readings', 'This meter has too many readings: delete old ones first.'],
    ['not_found', 'This place or reading no longer exists.'],
    ['network', 'Runsten cannot be reached. Try again in a moment.'],
    ['internal', 'The reading could not be saved. Try again in a moment.'],
  ] as const)('tells %s', async (code, text) => {
    const { w } = await mounted()
    deleteMeterReading.mockRejectedValue(new ApiError(500, code, code))
    await w.find('.delete').trigger('click')
    await flushPromises()
    expect(w.find('.error-summary li').text()).toBe(text)
  })

  // A failed deletion's error goes with the next action, never stays beside a right table.
  it("clears a failed deletion's error once the fields change", async () => {
    const { w } = await mounted()
    deleteMeterReading.mockRejectedValue(new ApiError(503, 'unavailable', 'down'))
    await w.find('.delete').trigger('click')
    await flushPromises()
    expect(w.find('.error-summary').exists()).toBe(true)
    await w.find('.index input').setValue('5')
    await flushPromises()
    expect(w.find('.error-summary').exists()).toBe(false)
  })

  // A field typed again while the reading is on its way keeps what was typed.
  it('keeps what is typed while a reading is being added', async () => {
    const { w } = await mounted()
    let done: (v: unknown) => void = () => {}
    addMeterReading.mockReturnValue(new Promise((r) => (done = r)))
    await w.find('.day input').setValue('2026-12-01')
    await w.find('.index input').setValue('1234')
    await w.find('form.add').trigger('submit')
    await w.find('.index input').setValue('1300')
    done(readings[0])
    await flushPromises()
    expect((w.find('.day input').element as HTMLInputElement).value).toBe('')
    expect((w.find('.index input').element as HTMLInputElement).value).toBe('1300')
  })

  // The button pressed goes with its row: the focus goes to the row now in its place.
  it('keeps the focus in the list once a reading is deleted', async () => {
    const { w } = await mounted()
    fetchMeterReadings.mockResolvedValue([readings[0]])
    await w.find('.delete').trigger('click')
    await flushPromises()
    expect(w.findAll('.delete')).toHaveLength(1)
    expect(document.activeElement).toBe(w.find('.delete').element)
    fetchMeterReadings.mockResolvedValue([])
    await w.find('.delete').trigger('click')
    await flushPromises()
    expect(document.activeElement?.id).toBe('meter-day')
    w.unmount()
  })
})
