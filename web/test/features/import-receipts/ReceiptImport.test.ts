import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import { chargeKeys, type ReceiptApplyResult, type ReceiptPreview } from '@/entities/charge'
import { placeKeys } from '@/entities/place'
import { statsKeys } from '@/entities/stats'
import { tripKeys } from '@/entities/trip'
import { ReceiptImport } from '@/features/import-receipts'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import applyFixture from '@fixtures/receipt-apply.json'
import previewFixture from '@fixtures/receipt-preview.json'
import { mountWith, testQueryClient } from '@test/utils'

const api = vi.hoisted(() => ({
  previewReceiptImport: vi.fn(),
  applyReceiptImport: vi.fn(),
}))
vi.mock('@/entities/charge', async (original) => ({
  ...(await original<typeof import('@/entities/charge')>()),
  ...api,
}))

function must<T>(v: T | undefined | null): T {
  if (v === undefined || v === null) throw new Error('expected value')
  return v
}

const preview = previewFixture as ReceiptPreview
const applyResult = applyFixture as ReceiptApplyResult
const item0 = must(preview.items[0])
const item1 = must(preview.items[1])
const item3 = must(preview.items[3])
const cand0 = must(item0.candidates[0])

const csvFile = new File(['billing_period_start,gross_amount,currency_code\n'], 'enbw.csv', {
  type: 'text/csv',
})
const vehicleLabels = new Map([
  ['0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a01', 'EX30'],
  ['00000000-0000-0000-0000-000000000002', 'XC40'],
])

let wrapper: VueWrapper | undefined

beforeEach(() => {
  for (const fn of Object.values(api)) fn.mockReset()
  i18n.global.locale.value = 'en'
  api.previewReceiptImport.mockResolvedValue(preview)
  api.applyReceiptImport.mockResolvedValue(applyResult)
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

async function mounted(currency: string | null = 'EUR') {
  const queryClient = testQueryClient()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const props = reactive({ currency, vehicleLabels })
  const m = mountWith(ReceiptImport, {
    queryClient,
    props,
    attachTo: document.body,
  })
  wrapper = m.wrapper
  await flushPromises()
  return { w: m.wrapper, invalidate, props }
}

async function upload(w: VueWrapper, ...files: File[]) {
  const input = w.find('.receipt-import input.picker')
  Object.defineProperty(input.element, 'files', { value: files, configurable: true })
  await input.trigger('change')
  await flushPromises()
}

describe('ReceiptImport', () => {
  it('keeps focus while checking and applies only available lines', async () => {
    const { w } = await mounted()
    const partial: ReceiptPreview = {
      ...preview,
      items: [item0, { ...item1, status: 'unavailable', candidates: [] }],
    }
    api.previewReceiptImport.mockResolvedValueOnce(partial)
    await upload(w, csvFile)
    expect(w.text()).toContain('Charger readings unavailable')
    const button = w.get('.apply-btn')
    expect(button.text()).toBe('Apply 1 cost')
    let finish: (v: ReceiptPreview) => void = () => {}
    api.previewReceiptImport.mockImplementationOnce(
      () =>
        new Promise<ReceiptPreview>((resolve) => {
          finish = resolve
        }),
    )
    ;(button.element as HTMLElement).focus()
    await button.trigger('click')
    await flushPromises()
    expect(document.activeElement).toBe(button.element)
    expect(button.attributes('disabled')).toBeUndefined()
    expect(button.attributes('aria-busy')).toBe('true')
    await button.trigger('click')
    expect(api.previewReceiptImport).toHaveBeenCalledTimes(2)
    finish({ ...partial, items: [item0, item1] })
    await flushPromises()
    expect(api.applyReceiptImport).toHaveBeenCalledTimes(1)
    expect(api.applyReceiptImport.mock.calls[0]?.[0]).toHaveLength(1)
  })

  it('requires a new choice when the match changes before applying', async () => {
    const { w } = await mounted()
    await upload(w, csvFile)
    api.previewReceiptImport.mockResolvedValueOnce({
      ...preview,
      items: [{ ...item0, candidates: item1.candidates }, ...preview.items.slice(1)],
    })
    await w.get('.apply-btn').trigger('click')
    await flushPromises()
    expect(api.applyReceiptImport).not.toHaveBeenCalled()
    expect(w.get('.apply-error').text()).toContain('matches changed')
    expect(w.get('.apply-btn').attributes('disabled')).toBeDefined()
  })

  it('does not apply when the new preview fails', async () => {
    const { w } = await mounted()
    await upload(w, csvFile)
    api.previewReceiptImport.mockRejectedValueOnce(new ApiError(500, 'internal', ''))
    await w.get('.apply-btn').trigger('click')
    await flushPromises()
    expect(api.applyReceiptImport).not.toHaveBeenCalled()
    expect(w.find('.preview-error').exists()).toBe(true)
  })

  it('disables upload and explains when no account currency is set', async () => {
    const { w } = await mounted(null)
    expect(w.find('.no-currency').text()).toContain('Choose an account currency')
    expect(w.find('.upload-btn').attributes('disabled')).toBeDefined()
  })

  it('previews a CSV, shows vehicle labels, invalid rows, and applies matched rows', async () => {
    const { w, invalidate } = await mounted('EUR')
    await upload(w, csvFile)

    expect(api.previewReceiptImport).toHaveBeenCalledTimes(1)
    expect(w.find('.invalid-rows').text()).toContain('enbw.csv, row 6')
    expect(w.findAll('fieldset.review-row')).toHaveLength(4)
    expect(w.find('fieldset.review-row legend').text()).toBe('Receipt row 2 (€18.42)')
    expect(w.find('.preview-panel').text()).toContain('XC40')
    expect(w.find('.preview-panel').text()).toContain('EX30')

    // Apply button submits the 2 pre-selected matched rows and invalidates cost queries.
    expect(w.find('.apply-btn').text()).toBe('Apply 2 costs')
    await w.find('.apply-btn').trigger('click')
    await flushPromises()

    expect(api.applyReceiptImport).toHaveBeenCalledWith(
      expect.arrayContaining([
        expect.objectContaining({
          vehicle_id: '00000000-0000-0000-0000-000000000002',
          amount_minor: 1842,
          replace: false,
        }),
        expect.objectContaining({
          vehicle_id: '0b5c6c3e-3f0e-4a57-9d3b-2f4f9e8d1a01',
          amount_minor: 650,
          replace: false,
        }),
      ]),
    )
    expect(w.find('.apply-report').text()).toContain('2 costs applied.')
    expect(w.find('.preview-panel').exists()).toBe(false)
    for (const queryKey of [
      chargeKeys.all(),
      chargeKeys.details(),
      chargeKeys.orphans(),
      placeKeys.unpricedAll(),
      statsKeys.every(),
      tripKeys.all(),
      tripKeys.details(),
    ]) {
      expect(invalidate).toHaveBeenCalledWith({ queryKey })
    }
  })

  it('prompts for an exchange rate on foreign-currency receipts, exposes aria-invalid, and converts amounts', async () => {
    // Only the CHF foreign-currency row + car1 EUR row, no target overlap.
    const foreignPreview: ReceiptPreview = {
      ...preview,
      items: [item1, item3],
      invalid_rows: [],
    }
    api.previewReceiptImport.mockResolvedValue(foreignPreview)

    const { w } = await mounted('EUR')
    await upload(w, csvFile)

    const box = w.find('.exchange-rate-box')
    expect(box.exists()).toBe(true)
    expect(box.text()).toContain(
      'The currency of your import (CHF) differs from your account currency (EUR).',
    )

    // Typing an intermediate decimal like "." does not prematurely flag aria-invalid;
    // blurring with invalid input exposes aria-invalid="true", and fixing clears it.
    const rateInput = box.find('input')
    await rateInput.setValue('.')
    await flushPromises()
    expect(rateInput.attributes('aria-invalid')).toBe('false')
    await rateInput.trigger('blur')
    await flushPromises()
    expect(rateInput.attributes('aria-invalid')).toBe('true')

    // Same blur-gated behavior on per-row override amount.
    const overrideInput = w.find('.override-input input')
    await overrideInput.setValue('12.345')
    await flushPromises()
    expect(overrideInput.attributes('aria-invalid')).toBe('false')
    await overrideInput.trigger('blur')
    await flushPromises()
    expect(overrideInput.attributes('aria-invalid')).toBe('true')
    await overrideInput.setValue('')
    await flushPromises()
    expect(overrideInput.attributes('aria-invalid')).toBe('false')

    // Enter exchange rate 1,07 -> converts 15.00 CHF to €16.05 and auto-selects the CHF row.
    await rateInput.setValue('1,07')
    await flushPromises()
    expect(rateInput.attributes('aria-invalid')).toBe('false')

    expect(w.find('.converted-amount').text()).toContain('€16.05')
    expect(w.find('.apply-btn').text()).toBe('Apply 2 costs')

    await w.find('.apply-btn').trigger('click')
    await flushPromises()

    expect(api.applyReceiptImport).toHaveBeenCalledWith(
      expect.arrayContaining([
        expect.objectContaining({
          vehicle_id: '00000000-0000-0000-0000-000000000002',
          amount_minor: 1605,
          note: 'SwissCharge — Abroad (15.00 CHF @ 1.07)',
        }),
      ]),
    )
  })

  it('requires explicit confirmation before replacing an existing cost', async () => {
    const conflictPreview: ReceiptPreview = {
      currency: 'EUR',
      invalid_rows: [],
      items: [
        {
          ...item0,
          status: 'conflict',
          candidates: [
            {
              ...cand0,
              existing_cost: { amount_minor: 1500, energy_kwh: null, note: 'Manual entry' },
            },
          ],
        },
      ],
    }
    api.previewReceiptImport.mockResolvedValue(conflictPreview)
    api.applyReceiptImport.mockResolvedValue({ applied: 1, replaced: 1 })

    const { w } = await mounted('EUR')
    await upload(w, csvFile)

    expect(w.find('.conflict-box').text()).toContain('Existing cost: €15.00 — Manual entry')
    expect(w.find('.apply-btn').attributes('disabled')).toBeDefined()

    const replaceInput = w.find('.replace-checkbox input')
    await replaceInput.setValue(true)
    await flushPromises()

    expect(w.find('.apply-btn').attributes('disabled')).toBeUndefined()
    await w.find('.apply-btn').trigger('click')
    await flushPromises()

    expect(api.applyReceiptImport).toHaveBeenCalledWith([
      expect.objectContaining({ replace: true, amount_minor: 1842 }),
    ])
    expect(w.find('.apply-report').text()).toContain('1 existing cost replaced.')
  })

  it('surfaces preview errors, focuses ErrorSummary on apply refusals, and restores focus on clear', async () => {
    api.previewReceiptImport.mockRejectedValueOnce(
      new ApiError(400, 'invalid_file', 'missing billing_period_start'),
    )
    const { w } = await mounted('EUR')
    await upload(w, csvFile)
    expect(w.find('.preview-error').text()).toContain('missing billing_period_start')

    api.previewReceiptImport.mockResolvedValueOnce(preview)
    api.applyReceiptImport.mockRejectedValueOnce(new ApiError(409, 'duplicate_receipt', ''))
    await upload(w, csvFile)
    await w.find('.apply-btn').trigger('click')
    await flushPromises()

    const summary = w.find('.error-summary.apply-error')
    expect(summary.exists()).toBe(true)
    expect(summary.text()).toContain('already imported')
    expect(document.activeElement).toBe(summary.element)

    await w.find('.clear-btn').trigger('click')
    await flushPromises()
    expect(w.find('.preview-panel').exists()).toBe(false)
    expect(document.activeElement).toBe(document.getElementById('receipt-import-upload'))
  })

  it('clears stale preview when account currency changes and ignores cancelled in-flight previews', async () => {
    const { w, props } = await mounted('EUR')
    await upload(w, csvFile)
    expect(w.find('.preview-panel').exists()).toBe(true)

    // Changing the account currency clears the stale preview without stealing focus.
    props.currency = 'CHF'
    await flushPromises()
    expect(w.find('.preview-panel').exists()).toBe(false)

    // Load a valid preview, then start a second preview that stays in flight:
    // Apply must be disabled while the replacement loads, and clearing must ignore
    // the in-flight response once it resolves.
    await upload(w, csvFile)
    expect(w.find('.apply-btn').attributes('disabled')).toBeUndefined()

    let resolveSecond: (v: ReceiptPreview) => void = () => {}
    api.previewReceiptImport.mockImplementationOnce(
      () => new Promise<ReceiptPreview>((resolve) => (resolveSecond = resolve)),
    )
    const input = w.find('.receipt-import input.picker')
    Object.defineProperty(input.element, 'files', { value: [csvFile], configurable: true })
    await input.trigger('change')
    await flushPromises()

    expect(w.find('.apply-btn').attributes('disabled')).toBeDefined()

    await w.find('.clear-btn').trigger('click')
    await flushPromises()
    expect(w.find('.preview-panel').exists()).toBe(false)

    resolveSecond(preview)
    await flushPromises()
    expect(w.find('.preview-panel').exists()).toBe(false)
  })

  it('preserves explicit row exclusions when a batch exchange rate becomes valid', async () => {
    const chfRowA = item3
    const chfRowB = {
      ...item3,
      row: 6,
      fingerprint: 'fp-chf-b',
      candidates: [must(item1.candidates[0])],
    }
    api.previewReceiptImport.mockResolvedValueOnce({
      currency: 'EUR',
      invalid_rows: [],
      items: [chfRowA, chfRowB],
    })

    const { w } = await mounted('EUR')
    await upload(w, csvFile)

    const overrides = w.findAll('.override-input input')
    const checkboxes = w.findAll('.row-select input')

    // Enter override on CHF row A (auto-selects A), then explicitly uncheck A.
    await must(overrides[0]).setValue('16.20')
    await flushPromises()
    expect((must(checkboxes[0]).element as HTMLInputElement).checked).toBe(true)

    await must(checkboxes[0]).setValue(false)
    await flushPromises()
    expect((must(checkboxes[0]).element as HTMLInputElement).checked).toBe(false)

    // Enter a batch CHF exchange rate -> selects untouched row B, keeps excluded row A unchecked.
    await w.find('.exchange-rate-box input').setValue('1.07')
    await flushPromises()
    expect((must(checkboxes[0]).element as HTMLInputElement).checked).toBe(false)
    expect((must(checkboxes[1]).element as HTMLInputElement).checked).toBe(true)
    expect(w.find('.apply-btn').text()).toBe('Apply 1 cost')
  })
})
