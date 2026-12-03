import { parsePeriod } from '@/shared/lib'

// A statement's period is a calendar month or quarter, as an employer refunds the
// charging at home: in the URL as 2026-11 or 2026-Q4.
export type StatementKind = 'month' | 'quarter'
export type StatementPeriod = { kind: StatementKind; year: number; index: number }

const monthRe = /^(\d{4})-(0[1-9]|1[0-2])$/
const quarterRe = /^(\d{4})-Q([1-4])$/

export function parseStatementPeriod(s: unknown): StatementPeriod | undefined {
  if (typeof s !== 'string') return undefined
  const m = monthRe.exec(s)
  if (m) return { kind: 'month', year: Number(m[1]), index: Number(m[2]) }
  const q = quarterRe.exec(s)
  if (q) return { kind: 'quarter', year: Number(q[1]), index: Number(q[2]) }
  return undefined
}

export function statementPeriodKey(p: StatementPeriod): string {
  return p.kind === 'month'
    ? `${p.year}-${String(p.index).padStart(2, '0')}`
    : `${p.year}-Q${p.index}`
}

const pad = (n: number) => String(n).padStart(2, '0')

// statementDays are the first and the last day of the period (YYYY-MM-DD).
export function statementDays(p: StatementPeriod): { from: string; to: string } {
  const first = p.kind === 'month' ? p.index : 3 * p.index - 2
  const last = p.kind === 'month' ? p.index : 3 * p.index
  const lastDay = new Date(Date.UTC(p.year, last, 0)).getUTCDate()
  return { from: `${p.year}-${pad(first)}-01`, to: `${p.year}-${pad(last)}-${pad(lastDay)}` }
}

// statementBounds are the instants the API takes: the reader's midnights, as the lists'.
export function statementBounds(p: StatementPeriod): { from: string; to: string } {
  const d = statementDays(p)
  const period = parsePeriod(d.from, d.to)
  // Two real days in order: always valid.
  return period.valid ? { from: period.from ?? '', to: period.to ?? '' } : { from: '', to: '' }
}

// periodOf is the month or quarter holding a day.
export function periodOf(kind: StatementKind, day: Date): StatementPeriod {
  const month = day.getMonth() + 1
  return { kind, year: day.getFullYear(), index: kind === 'month' ? month : Math.ceil(month / 3) }
}

// shift moves a period by n of its kind, back when n is negative.
export function shift(p: StatementPeriod, n: number): StatementPeriod {
  const per = p.kind === 'month' ? 12 : 4
  const i = p.year * per + (p.index - 1) + n
  return { kind: p.kind, year: Math.floor(i / per), index: (i % per) + 1 }
}

// defaultPeriod is the last month over: a statement is made once its period ended.
export function defaultPeriod(today: Date): StatementPeriod {
  return shift(periodOf('month', today), -1)
}

// recentPeriods are the periods of a kind to choose from, the current one first, then
// the count before it; and the one shown, when it is older.
export function recentPeriods(
  kind: StatementKind,
  today: Date,
  shown: StatementPeriod,
  count = kind === 'month' ? 24 : 8,
): StatementPeriod[] {
  const now = periodOf(kind, today)
  const out = Array.from({ length: count + 1 }, (_, i) => shift(now, -i))
  const key = statementPeriodKey(shown)
  if (shown.kind === kind && !out.some((p) => statementPeriodKey(p) === key)) out.push(shown)
  return out
}

// The refund's price per kWh, as typed: a decimal of at most 5 places, as a tariff's.
const priceRe = /^\d{1,3}([.,]\d{1,5})?$/

export function parsePrice(s: unknown): number | undefined {
  if (typeof s !== 'string' || !priceRe.test(s.trim())) return undefined
  return Number(s.trim().replace(',', '.'))
}

// amountMinor is the refund of energy kWh at price, in minor units of a currency of
// digits: rounded once, on the total, as the statement prints it.
export function amountMinor(energyKWh: number, price: number, digits: number): number {
  return Math.round(Number((energyKWh * price * 10 ** digits).toFixed(6)))
}
