// A meter's index as typed: up to nine digits, a point or a comma, up to three decimals,
// as the API keeps it.
const indexPattern = /^\d{1,9}([.,]\d{1,3})?$/

// parseIndex reads an index in kWh; undefined when it is not one.
export function parseIndex(text: string): number | undefined {
  const s = text.trim()
  return indexPattern.test(s) ? Number(s.replace(',', '.')) : undefined
}

// readAtOf is the instant of a day (YYYY-MM-DD) and a time (HH:MM, midnight when empty)
// in the browser's zone, as the API takes it; undefined without a valid day.
export function readAtOf(day: string, time: string): string | undefined {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(day) || (time !== '' && !/^\d{2}:\d{2}$/.test(time)))
    return undefined
  const d = new Date(`${day}T${time || '00:00'}:00`)
  return Number.isNaN(d.getTime()) ? undefined : d.toISOString()
}
