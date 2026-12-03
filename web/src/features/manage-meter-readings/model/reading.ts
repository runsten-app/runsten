// A meter's index as typed: up to nine digits, a point or a comma, up to three decimals,
// as the API keeps it.
const indexPattern = /^\d{1,9}([.,]\d{1,3})?$/

// maxIndex is the API's bound on an index, in kWh.
export const maxIndex = 999_999_999

// parseIndex reads an index in kWh; undefined when it is not one, or above the API's bound.
export function parseIndex(text: string): number | undefined {
  const s = text.trim()
  if (!indexPattern.test(s)) return undefined
  const n = Number(s.replace(',', '.'))
  return n <= maxIndex ? n : undefined
}

// readAtOf is the instant of a day (YYYY-MM-DD) and a time (HH:MM, midnight when empty)
// in the browser's zone, as the API takes it; undefined without a valid day.
export function readAtOf(day: string, time: string): string | undefined {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(day) || (time !== '' && !/^\d{2}:\d{2}$/.test(time)))
    return undefined
  const d = new Date(`${day}T${time || '00:00'}:00`)
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString()
}
