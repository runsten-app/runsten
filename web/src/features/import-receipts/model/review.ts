import type {
  ReceiptApplyItem,
  ReceiptCandidate,
  ReceiptLine,
  ReceiptMatchStatus,
  ReceiptPreviewItem,
} from '@/entities/charge'
import { minorDigits, parseAmount, parseDecimal } from '@/shared/lib'

export const MAX_AMOUNT_MINOR = 1_000_000_000
export const MAX_NOTE_RUNES = 500

export interface ReviewRow {
  key: string
  item: ReceiptPreviewItem
  selected: boolean
  excluded: boolean
  candidateKey: string | null
  replace: boolean
  // Optional target amount typed in the account's currency for a currency_mismatch row,
  // overriding the per-currency exchange rate.
  overrideAmount: string
}

export interface ReviewIssues {
  missingCandidate: Set<string>
  duplicateTargets: Set<string>
  needsReplace: Set<string>
  invalidConversion: Set<string>
}

export interface BuildResult {
  items: ReceiptApplyItem[]
  issues: ReviewIssues
  canApply: boolean
}

export function candidateKey(c: Pick<ReceiptCandidate, 'vehicle_id' | 'charge_id'>): string {
  return `${c.vehicle_id.toLowerCase()}|${c.charge_id}`
}

export function safeMinorDigits(code: string): number {
  try {
    return minorDigits(code)
  } catch {
    return 2
  }
}

export function initReviewRows(items: ReceiptPreviewItem[]): ReviewRow[] {
  return items.map((item, idx) => {
    const first = item.candidates.length === 1 ? item.candidates[0] : undefined
    const single = first ? candidateKey(first) : null
    return {
      key: String(idx),
      item,
      selected: item.status === 'matched',
      excluded: false,
      candidateKey:
        item.status === 'matched' ||
        item.status === 'conflict' ||
        (item.status === 'currency_mismatch' && single !== null)
          ? single
          : null,
      replace: false,
      overrideAmount: '',
    }
  })
}

export function chosenCandidate(row: ReviewRow): ReceiptCandidate | null {
  if (!row.candidateKey) return null
  return row.item.candidates.find((c) => candidateKey(c) === row.candidateKey) ?? null
}

// isSelectable reports whether a row can potentially be included in the apply batch.
export function isSelectable(row: ReviewRow, accountCurrency: string | null): boolean {
  if (!accountCurrency) return false
  const st = row.item.status
  if (st === 'unavailable' || st === 'unmatched' || st === 'already_imported') return false
  return row.item.candidates.length > 0
}

// foreignCurrencies lists the unique foreign ISO currency codes among currency_mismatch
// lines that matched at least one candidate charge, sorted alphabetically.
export function foreignCurrencies(
  items: ReceiptPreviewItem[],
  accountCurrency: string | null,
): string[] {
  if (!accountCurrency) return []
  const codes = new Set<string>()
  for (const item of items) {
    if (item.status === 'currency_mismatch' && item.candidates.length > 0) {
      codes.add(item.line.currency_code)
    }
  }
  return [...codes].sort()
}

// parseExchangeRate reads a positive decimal exchange rate ("1.07" or "1,07").
export function parseExchangeRate(raw: string): number | null {
  const n = parseDecimal(raw)
  if (n === null || !Number.isFinite(n) || n <= 0) return null
  return n
}

interface ScaledDecimal {
  digits: bigint
  scale: number
}

// parsePositiveDecimal parses a non-negative decimal string (optionally in scientific
// notation, as Number.prototype.toString may emit) into exact integer digits * 10^-scale.
function parseScaledDecimal(raw: string): ScaledDecimal | null {
  const s = raw.trim().replace(',', '.').replace(/^\+/, '')
  const m =
    /^(\d+)(?:\.(\d*))?(?:[eE]([+-]?\d+))?$/.exec(s) ?? /^()\.(\d+)(?:[eE]([+-]?\d+))?$/.exec(s)
  if (!m) return null
  const intPart = m[1] || '0'
  const fracPart = (m[2] || '').replace(/0+$/, '')
  const exp = m[3] ? Number(m[3]) : 0
  if (!Number.isSafeInteger(exp)) return null
  const combined = `${intPart}${fracPart}`.replace(/^0+/, '') || '0'
  const scale = fracPart.length - exp
  if (scale < -30 || scale > 30) return null
  if (scale < 0) {
    return { digits: BigInt(combined) * 10n ** BigInt(-scale), scale: 0 }
  }
  return { digits: BigInt(combined), scale }
}

// convertAmountMinor converts a foreign major-unit amount into integer minor units of
// the account's currency using exact decimal multiplication (rounded half-up once to
// accountDigits), returning null if out of the API's allowed range.
export function convertAmountMinor(
  grossMajor: number,
  rate: number | string,
  accountDigits: number,
): number | null {
  if (!Number.isFinite(grossMajor) || grossMajor < 0) return null
  let rateStr: string
  if (typeof rate === 'number') {
    if (!Number.isFinite(rate) || rate <= 0) return null
    rateStr = String(rate)
  } else {
    if (parseExchangeRate(rate) === null) return null
    rateStr = rate
  }
  const a = parseScaledDecimal(String(grossMajor))
  const b = parseScaledDecimal(rateStr)
  if (!a || !b) return null
  const prod = a.digits * b.digits
  const totalScale = a.scale + b.scale
  let minor: bigint
  if (totalScale <= accountDigits) {
    minor = prod * 10n ** BigInt(accountDigits - totalScale)
  } else {
    const divisor = 10n ** BigInt(totalScale - accountDigits)
    const q = prod / divisor
    const rem = prod % divisor
    minor = rem * 2n >= divisor ? q + 1n : q
  }
  if (minor < 0n || minor > BigInt(MAX_AMOUNT_MINOR)) return null
  return Number(minor)
}

// resolvedAmountMinor returns the minor-unit amount in the account's currency for row,
// or null when a currency_mismatch row has no valid conversion yet.
export function resolvedAmountMinor(
  row: ReviewRow,
  rates: Record<string, string>,
  accountDigits: number,
): { minor: number | null; usedRate: string | null; invalidOverride: boolean } {
  if (row.item.status !== 'currency_mismatch') {
    const m = row.item.line.gross_amount_minor
    return {
      minor: m >= 0 && m <= MAX_AMOUNT_MINOR ? m : null,
      usedRate: null,
      invalidOverride: false,
    }
  }
  const override = row.overrideAmount.trim()
  if (override !== '') {
    const parsed = parseAmount(override, accountDigits)
    if (parsed === null || parsed < 0 || parsed > MAX_AMOUNT_MINOR) {
      return { minor: null, usedRate: null, invalidOverride: true }
    }
    return { minor: parsed, usedRate: null, invalidOverride: false }
  }
  const rawRate = (rates[row.item.line.currency_code] ?? '').trim()
  if (parseExchangeRate(rawRate) === null) {
    return { minor: null, usedRate: null, invalidOverride: false }
  }
  const minor = convertAmountMinor(row.item.line.gross_amount, rawRate, accountDigits)
  return {
    minor,
    usedRate: minor !== null ? rawRate.replace(',', '.').replace(/^\+/, '') : null,
    invalidOverride: false,
  }
}

function truncateRunes(s: string, max: number): string {
  const runes = Array.from(s)
  if (runes.length <= max) return s
  return runes.slice(0, max).join('')
}

// convertedNote appends the original foreign-currency amount (and rate when used) to the
// receipt note, capped at MAX_NOTE_RUNES Unicode code points.
export function convertedNote(
  baseNote: string | null,
  line: ReceiptLine,
  usedRate: string | null,
  maxRunes = MAX_NOTE_RUNES,
): string | null {
  const digits = safeMinorDigits(line.currency_code)
  const orig = `${line.gross_amount.toFixed(digits)} ${line.currency_code}`
  const suffix = usedRate ? `(${orig} @ ${usedRate})` : `(${orig})`
  const cleanBase = (baseNote ?? '').trim()
  if (!cleanBase) return truncateRunes(suffix, maxRunes)
  const combined = `${cleanBase} ${suffix}`
  if (Array.from(combined).length <= maxRunes) return combined
  const suffixLen = Array.from(suffix).length
  const budget = maxRunes - suffixLen - 1
  if (budget <= 0) return truncateRunes(suffix, maxRunes)
  return `${truncateRunes(cleanBase, budget).trimEnd()} ${suffix}`
}

export function previewCounts(items: ReceiptPreviewItem[]): Record<ReceiptMatchStatus, number> {
  const counts: Record<ReceiptMatchStatus, number> = {
    matched: 0,
    ambiguous: 0,
    conflict: 0,
    currency_mismatch: 0,
    already_imported: 0,
    unavailable: 0,
    unmatched: 0,
  }
  for (const item of items) counts[item.status]++
  return counts
}

export function buildApplyItems(
  rows: ReviewRow[],
  rates: Record<string, string>,
  accountCurrency: string | null,
): BuildResult {
  const issues: ReviewIssues = {
    missingCandidate: new Set(),
    duplicateTargets: new Set(),
    needsReplace: new Set(),
    invalidConversion: new Set(),
  }
  if (!accountCurrency) {
    return { items: [], issues, canApply: false }
  }
  const digits = safeMinorDigits(accountCurrency)
  const byTarget = new Map<string, string[]>()
  const items: ReceiptApplyItem[] = []

  for (const row of rows) {
    if (!row.selected) continue
    const cand = chosenCandidate(row)
    if (!cand) {
      issues.missingCandidate.add(row.key)
      continue
    }
    const tKey = candidateKey(cand)
    const list = byTarget.get(tKey) ?? []
    list.push(row.key)
    byTarget.set(tKey, list)

    if (cand.existing_cost !== null && !row.replace) {
      issues.needsReplace.add(row.key)
    }

    const { minor, usedRate } = resolvedAmountMinor(row, rates, digits)
    if (minor === null) {
      issues.invalidConversion.add(row.key)
      continue
    }

    const note =
      row.item.status === 'currency_mismatch'
        ? convertedNote(row.item.line.note, row.item.line, usedRate)
        : row.item.line.note

    items.push({
      vehicle_id: cand.vehicle_id,
      charge_id: cand.charge_id,
      amount_minor: minor,
      energy_kwh: row.item.line.billed_quantity_kwh,
      note: note && note.trim() !== '' ? note : null,
      fingerprint: row.item.fingerprint,
      replace: row.replace,
    })
  }

  for (const keys of byTarget.values()) {
    if (keys.length > 1) {
      for (const k of keys) issues.duplicateTargets.add(k)
    }
  }

  const hasIssues =
    issues.missingCandidate.size > 0 ||
    issues.duplicateTargets.size > 0 ||
    issues.needsReplace.size > 0 ||
    issues.invalidConversion.size > 0

  return {
    items: hasIssues ? [] : items,
    issues,
    canApply: !hasIssues && items.length > 0,
  }
}
