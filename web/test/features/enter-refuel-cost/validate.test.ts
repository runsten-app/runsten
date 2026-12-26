import { describe, expect, it } from 'vitest'
import type { RefuelCost } from '@/entities/refuel'
import { draftOf, fields, validate } from '@/features/enter-refuel-cost/model/validate'
import entered from '@fixtures/refuel-cost.json'
import settings from '@fixtures/settings.json'

const limits = settings.limits.entered_cost
const field = fields('r1')

const draft = (d: Partial<{ amount: string; litres: string; note: string }>) => ({
  amount: '',
  litres: '',
  note: '',
  ...d,
})

describe('validate an entered refuel cost', () => {
  it('builds the body, in minor units, blanks as none', () => {
    expect(
      validate(draft({ amount: '89,50', litres: '48,2', note: '  Total  ' }), 2, limits, 'r1'),
    ).toEqual({ issues: [], cost: { amount_minor: 8950, litres: 48.2, note: 'Total' } })
    expect(validate(draft({ amount: '0' }), 2, limits, 'r1').cost).toEqual({
      amount_minor: 0,
      litres: null,
      note: null,
    })
  })

  it('tells each broken rule by the field of the refuel', () => {
    const checked = validate(
      draft({ litres: String(limits.litres_max + 1), note: 'x'.repeat(limits.note_chars + 1) }),
      2,
      limits,
      'r1',
    )
    expect(checked.cost).toBeNull()
    expect(checked.issues).toEqual([
      { field: field.amount, rule: 'required' },
      { field: field.litres, rule: 'aboveZero', params: { max: limits.litres_max } },
      { field: field.note, rule: 'tooLong', params: { max: limits.note_chars } },
    ])
  })

  it.each(['0', '-1'])('refuses %s litres', (litres) => {
    expect(validate(draft({ amount: '1', litres }), 2, limits, 'r1').issues[0]?.rule).toBe(
      'aboveZero',
    )
  })

  it('refuses litres that are no number', () => {
    expect(validate(draft({ amount: '1', litres: 'full' }), 2, limits, 'r1').issues).toEqual([
      { field: field.litres, rule: 'notNumber' },
    ])
  })

  it('starts from the entered cost', () => {
    expect(draftOf(entered.cost as RefuelCost, 2)).toEqual({
      amount: '987.50',
      litres: '56.12',
      note: 'OK, pump 3',
    })
    expect(draftOf(null, 2)).toEqual(draft({}))
  })
})
