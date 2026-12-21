import { describe, expect, it } from 'vitest'
import type { ReceiptPreview, ReceiptPreviewItem } from '@/entities/charge'
import {
  buildApplyItems,
  candidateKey,
  convertAmountMinor,
  convertedNote,
  foreignCurrencies,
  initReviewRows,
  isSelectable,
  MAX_NOTE_RUNES,
  parseExchangeRate,
  previewCounts,
  resolvedAmountMinor,
} from '@/features/import-receipts/model/review'
import previewFixture from '@fixtures/receipt-preview.json'

const preview = previewFixture as ReceiptPreview

function must<T>(v: T | undefined | null): T {
  if (v === undefined || v === null) throw new Error('expected value')
  return v
}

const item0 = must(preview.items[0])
const item2 = must(preview.items[2])
const item3 = must(preview.items[3])
const cand0 = must(item0.candidates[0])
const cand3 = must(item3.candidates[0])

describe('receipt review model', () => {
  it('initializes review rows per status', () => {
    const items: ReceiptPreviewItem[] = [
      item0, // matched
      { ...item0, status: 'ambiguous' },
      {
        ...item0,
        status: 'conflict',
        candidates: [
          {
            ...cand0,
            existing_cost: { amount_minor: 1500, energy_kwh: null, note: 'Manual' },
          },
        ],
      },
      item3, // currency_mismatch with 1 candidate
      { ...item2, status: 'already_imported' },
      item2, // unmatched
    ]
    const rows = initReviewRows(items)
    expect(must(rows[0]).selected).toBe(true)
    expect(must(rows[0]).candidateKey).toBe(candidateKey(cand0))
    expect(must(rows[1]).selected).toBe(false)
    expect(must(rows[1]).candidateKey).toBeNull()
    expect(must(rows[2]).selected).toBe(false)
    expect(must(rows[2]).candidateKey).not.toBeNull()
    expect(must(rows[3]).selected).toBe(false)
    expect(must(rows[3]).candidateKey).toBe(candidateKey(cand3))
    expect(isSelectable(must(rows[4]), 'EUR')).toBe(false)
    expect(isSelectable(must(rows[5]), 'EUR')).toBe(false)
    expect(isSelectable(must(rows[0]), null)).toBe(false)
  })

  it('lists foreign currencies only for currency_mismatch lines with candidates', () => {
    const unmatchedUSD: ReceiptPreviewItem = {
      ...item2,
      status: 'currency_mismatch',
      line: { ...item2.line, currency_code: 'USD' },
      candidates: [],
    }
    const sekMatched: ReceiptPreviewItem = {
      ...item3,
      line: { ...item3.line, currency_code: 'SEK' },
    }
    expect(foreignCurrencies([...preview.items, unmatchedUSD, sekMatched], 'EUR')).toEqual([
      'CHF',
      'SEK',
    ])
    expect(foreignCurrencies(preview.items, null)).toEqual([])
  })

  it('parses positive exchange rates with dot or comma and rejects invalid input', () => {
    expect(parseExchangeRate('1.07')).toBeCloseTo(1.07)
    expect(parseExchangeRate('1,075')).toBeCloseTo(1.075)
    expect(parseExchangeRate('0')).toBeNull()
    expect(parseExchangeRate('-1.2')).toBeNull()
    expect(parseExchangeRate('abc')).toBeNull()
    expect(parseExchangeRate('')).toBeNull()
  })

  it('converts major foreign amounts to account minor units safely', () => {
    expect(convertAmountMinor(15, 1.07, 2)).toBe(1605)
    expect(convertAmountMinor(1, '1.005', 2)).toBe(101)
    expect(convertAmountMinor(1, 1.005, 2)).toBe(101)
    expect(convertAmountMinor(15, `1.${'0'.repeat(35)}`, 2)).toBe(1500)
    expect(convertAmountMinor(15, 150.4, 0)).toBe(2256)
    expect(convertAmountMinor(0, 1.07, 2)).toBe(0)
    expect(convertAmountMinor(1e9, 2, 2)).toBeNull()
  })

  it('appends original foreign currency and rate to note within 500 runes', () => {
    const line = item3.line // 15 CHF, note "SwissCharge — Abroad"
    expect(convertedNote(line.note, line, '1.07')).toBe('SwissCharge — Abroad (15.00 CHF @ 1.07)')
    expect(convertedNote(null, line, null)).toBe('(15.00 CHF)')

    const longBase = 'é'.repeat(MAX_NOTE_RUNES)
    const truncated = must(convertedNote(longBase, line, '1.07'))
    expect(Array.from(truncated).length).toBeLessThanOrEqual(MAX_NOTE_RUNES)
    expect(truncated.endsWith('(15.00 CHF @ 1.07)')).toBe(true)
  })

  it('builds apply items with exchange rate, per-row override, duplicate & conflict checks', () => {
    const rows = initReviewRows(preview.items)
    const r0 = must(rows[0])
    const r3 = must(rows[3])
    // Default matched rows (0 and 1) build cleanly.
    const base = buildApplyItems(rows, {}, 'EUR')
    expect(base.canApply).toBe(true)
    expect(base.items).toHaveLength(2)

    // Selecting row 3 (CHF targeting car2, same as row 0) without a rate flags both
    // duplicateTargets and invalidConversion.
    r3.selected = true
    const bad = buildApplyItems(rows, {}, 'EUR')
    expect(bad.canApply).toBe(false)
    expect(bad.issues.duplicateTargets.has('0')).toBe(true)
    expect(bad.issues.duplicateTargets.has('3')).toBe(true)
    expect(bad.issues.invalidConversion.has('3')).toBe(true)

    // Deselect row 0 and provide a CHF exchange rate -> succeeds with converted amount & note.
    r0.selected = false
    const converted = buildApplyItems(rows, { CHF: '1,07' }, 'EUR')
    expect(converted.canApply).toBe(true)
    expect(converted.items).toHaveLength(2)
    const chfItem = must(converted.items[1])
    expect(chfItem.amount_minor).toBe(1605)
    expect(chfItem.note).toBe('SwissCharge — Abroad (15.00 CHF @ 1.07)')

    // Per-row override takes precedence over the batch rate and omits "@ rate".
    r3.overrideAmount = '16,20'
    const overridden = buildApplyItems(rows, { CHF: '1,07' }, 'EUR')
    expect(overridden.canApply).toBe(true)
    expect(must(overridden.items[1]).amount_minor).toBe(1620)
    expect(must(overridden.items[1]).note).toBe('SwissCharge — Abroad (15.00 CHF)')

    // Invalid per-row override blocks apply even if a batch rate exists.
    r3.overrideAmount = '16.123'
    const invalidOverride = resolvedAmountMinor(r3, { CHF: '1.07' }, 2)
    expect(invalidOverride.minor).toBeNull()
    expect(invalidOverride.invalidOverride).toBe(true)
  })

  it('requires explicit replace for candidates with an existing cost', () => {
    const conflictItem: ReceiptPreviewItem = {
      ...item0,
      status: 'conflict',
      candidates: [
        {
          ...cand0,
          existing_cost: { amount_minor: 1500, energy_kwh: null, note: 'Manual' },
        },
      ],
    }
    const rows = initReviewRows([conflictItem])
    const r0 = must(rows[0])
    r0.selected = true
    expect(buildApplyItems(rows, {}, 'EUR').issues.needsReplace.has('0')).toBe(true)

    r0.replace = true
    const ok = buildApplyItems(rows, {}, 'EUR')
    expect(ok.canApply).toBe(true)
    expect(must(ok.items[0]).replace).toBe(true)
  })

  it('counts statuses accurately', () => {
    expect(previewCounts(preview.items)).toEqual({
      matched: 2,
      ambiguous: 0,
      conflict: 0,
      currency_mismatch: 1,
      already_imported: 0,
      unavailable: 0,
      unmatched: 1,
    })
  })
})
