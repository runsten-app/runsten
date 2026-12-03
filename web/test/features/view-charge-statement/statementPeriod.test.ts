import { describe, expect, it } from 'vitest'
import {
  amountMinor,
  defaultPeriod,
  parsePrice,
  parseStatementPeriod,
  recentPeriods,
  shift,
  statementBounds,
  statementDays,
  statementPeriodKey,
} from '@/features/view-charge-statement'

describe('statement periods', () => {
  it('reads a month or a quarter of the URL, and nothing else', () => {
    expect(parseStatementPeriod('2026-11')).toEqual({ kind: 'month', year: 2026, index: 11 })
    expect(parseStatementPeriod('2026-Q4')).toEqual({ kind: 'quarter', year: 2026, index: 4 })
    for (const s of ['2026-13', '2026-Q5', '2026', 'Q4', '', undefined, ['2026-11']])
      expect(parseStatementPeriod(s)).toBeUndefined()
    expect(statementPeriodKey({ kind: 'month', year: 2026, index: 2 })).toBe('2026-02')
    expect(statementPeriodKey({ kind: 'quarter', year: 2026, index: 1 })).toBe('2026-Q1')
  })

  it('gives its days, and the midnights of the reader around them', () => {
    expect(statementDays({ kind: 'month', year: 2028, index: 2 })).toEqual({
      from: '2028-02-01',
      to: '2028-02-29',
    })
    expect(statementDays({ kind: 'quarter', year: 2026, index: 4 })).toEqual({
      from: '2026-10-01',
      to: '2026-12-31',
    })
    // The tests run in UTC.
    expect(statementBounds({ kind: 'quarter', year: 2026, index: 4 })).toEqual({
      from: '2026-10-01T00:00:00.000Z',
      to: '2027-01-01T00:00:00.000Z',
    })
  })

  it('moves across years, defaults to the last month over, and lists the recent ones', () => {
    expect(shift({ kind: 'month', year: 2026, index: 1 }, -1)).toEqual({
      kind: 'month',
      year: 2025,
      index: 12,
    })
    expect(shift({ kind: 'quarter', year: 2026, index: 4 }, 1)).toEqual({
      kind: 'quarter',
      year: 2027,
      index: 1,
    })
    const today = new Date(2027, 0, 15)
    expect(defaultPeriod(today)).toEqual({ kind: 'month', year: 2026, index: 12 })
    const quarters = recentPeriods('quarter', today, { kind: 'month', year: 2026, index: 12 })
    expect(quarters.map(statementPeriodKey)).toEqual([
      '2027-Q1',
      '2026-Q4',
      '2026-Q3',
      '2026-Q2',
      '2026-Q1',
      '2025-Q4',
      '2025-Q3',
      '2025-Q2',
      '2025-Q1',
    ])
    // An older period of the URL stays among them.
    const old = { kind: 'quarter', year: 2020, index: 2 } as const
    expect(recentPeriods('quarter', today, old).at(-1)).toEqual(old)
  })

  it('reads a price as typed, and rounds the refund once, on the total', () => {
    expect(parsePrice('0.2534')).toBe(0.2534)
    expect(parsePrice(' 0,25 ')).toBe(0.25)
    expect(parsePrice('1')).toBe(1)
    for (const s of ['', 'abc', '0.123456', '-1', '1e3', undefined])
      expect(parsePrice(s)).toBeUndefined()
    // 49.46 kWh at 0.2534: 12.533164, 12.53.
    expect(amountMinor(49.46, 0.2534, 2)).toBe(1253)
    // 1.005 × 1 is not 1.00 for a float: 1.01.
    expect(amountMinor(1.005, 1, 2)).toBe(101)
    expect(amountMinor(30, 1.5, 0)).toBe(45)
  })
})
