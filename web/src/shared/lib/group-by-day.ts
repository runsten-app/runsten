import { datedAt, dayKey, type Bounds } from './event-time'

// day is the key of the day (YYYY-MM-DD), at a time within it to name it by.
export type DayGroup<T> = { day: string; at: string; items: T[] }

// groupByDay splits events, newest first as the API orders them, by the day each is
// dated on (datedAt, in the reader's time zone), keeping their order.
export function groupByDay<T extends { start: Bounds }>(
  items: readonly T[],
  timeZone?: string,
): DayGroup<T>[] {
  const groups: DayGroup<T>[] = []
  for (const item of items) {
    const at = datedAt(item)
    const day = dayKey(at, timeZone)
    const last = groups.at(-1)
    if (last?.day === day) last.items.push(item)
    else groups.push({ day, at, items: [item] })
  }
  return groups
}
