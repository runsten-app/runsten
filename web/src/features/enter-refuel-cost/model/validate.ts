import type { EnteredRefuelCost, RefuelCost } from '@/entities/refuel'
import type { EnteredCostLimits } from '@/entities/settings'
import { amountInput, checkAmount, parseDecimal, type AmountIssue } from '@/shared/lib'

// fields names every issue of a refuel's form by the element that shows it: the error
// summary leads there. A list holds many refuels, so each ID holds the refuel's.
export const fields = (refuel: string) => ({
  amount: `refuel-cost-amount-${refuel}`,
  litres: `refuel-cost-litres-${refuel}`,
  note: `refuel-cost-note-${refuel}`,
})

// The fields as typed: numbers stay text until checked (a point or a comma).
export type CostDraft = { amount: string; litres: string; note: string }

export type Rule = AmountIssue['rule'] | 'aboveZero' | 'tooLong'
export type Issue = { field: string; rule: Rule; params?: Record<string, number> }
export type Checked = { issues: Issue[]; cost: EnteredRefuelCost | null }

// draftOf starts from the entered cost, if any.
export function draftOf(cost: RefuelCost | null, digits: number): CostDraft {
  if (!cost) return { amount: '', litres: '', note: '' }
  return {
    amount: amountInput(cost.amount_minor, digits),
    litres: cost.litres === null ? '' : String(cost.litres),
    note: cost.note ?? '',
  }
}

// validate checks a draft with the API's rules (EnteredRefuelCost, within its limits), in
// a currency of digits decimals, and gives the body to send when it breaks none.
export function validate(
  d: CostDraft,
  digits: number,
  limits: EnteredCostLimits,
  refuel: string,
): Checked {
  const field = fields(refuel)
  const issues: Issue[] = []

  const { amount, issue } = checkAmount(d.amount, digits, limits.amount_minor_max)
  if (issue) issues.push({ field: field.amount, ...issue })

  let litres: number | null = null
  if (d.litres.trim()) {
    litres = parseDecimal(d.litres)
    if (litres === null) issues.push({ field: field.litres, rule: 'notNumber' })
    else if (litres <= 0 || litres > limits.litres_max)
      issues.push({ field: field.litres, rule: 'aboveZero', params: { max: limits.litres_max } })
  }

  const note = d.note.trim()
  // In characters, as the API counts them, not UTF-16 units.
  if ([...note].length > limits.note_chars)
    issues.push({ field: field.note, rule: 'tooLong', params: { max: limits.note_chars } })

  if (issues.length || amount === null) return { issues, cost: null }
  return { issues, cost: { amount_minor: amount, litres, note: note || null } }
}
