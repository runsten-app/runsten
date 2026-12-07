import { dayKey } from './event-time'

// day is the key of the day (YYYY-MM-DD), at a time within it to name it by.
export type DayGroup<T> = { day: string; at: string; items: T[] }

// groupByDay splits events, newest first, by the day each had certainly started on
// (start.before, in the reader's time zone), keeping their order. Using start.before
// keeps normal events on their start day while placing an event whose start bound spans
// midnight (an overnight offline stretch) on the day it actually happened.
export function groupByDay<T extends { start: { after: string; before: string } }>(
  items: readonly T[],
  timeZone?: string,
): DayGroup<T>[] {
  const groups = new Map<string, DayGroup<T>>()
  for (const item of items) {
    const day = dayKey(item.start.before, timeZone)
    let group = groups.get(day)
    if (!group) {
      group = { day, at: item.start.before, items: [] }
      groups.set(day, group)
    }
    group.items.push(item)
  }
  return [...groups.values()]
}
