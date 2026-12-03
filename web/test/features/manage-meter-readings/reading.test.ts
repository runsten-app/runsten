import { describe, expect, it } from 'vitest'
import { parseIndex, readAtOf } from '@/features/manage-meter-readings'

describe('parseIndex', () => {
  it('reads an index with a point or a comma, up to three decimals', () => {
    expect(parseIndex('12345')).toBe(12345)
    expect(parseIndex(' 12345,678 ')).toBe(12345.678)
    expect(parseIndex('0.5')).toBe(0.5)
    expect(parseIndex('999999999')).toBe(999_999_999)
    for (const bad of [
      '',
      '-1',
      '1.2345',
      '1e3',
      '1 000',
      '1234567890',
      '999999999.5',
      'abc',
      '1,',
    ])
      expect(parseIndex(bad), bad).toBeUndefined()
  })
})

describe('readAtOf', () => {
  it("is the instant of a day and a time in the browser's zone, midnight without a time", () => {
    expect(readAtOf('2026-12-01', '09:30')).toBe(new Date(2026, 11, 1, 9, 30).toISOString())
    expect(readAtOf('2026-12-01', '')).toBe(new Date(2026, 11, 1).toISOString())
    expect(readAtOf('', '09:30')).toBeUndefined()
    expect(readAtOf('2026-12-01', '9h')).toBeUndefined()
    expect(readAtOf('2026-13-45', '')).toBeUndefined()
  })
})
