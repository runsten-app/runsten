import { dayKey } from './event-time'

// day is the key of the day (YYYY-MM-DD), at a time within it to name it by.
export type DayGroup<T> = { day: string; at: string; items: T[] }

// groupByDay splits events, newest first, by the day of the timestamp chosen by at
// (start.after by default, in the reader's time zone), keeping their order.
export function groupByDay<T extends { start: { after: string; before: string } }>(
  items: readonly T[],
  timeZone?: string,
  at: (item: T) => string = (item) => item.start.after,
): DayGroup<T>[] {
  const groups = new Map<string, DayGroup<T>>()
  for (const item of items) {
    const instant = at(item)
    const day = dayKey(instant, timeZone)
    let group = groups.get(day)
    if (!group) {
      group = { day, at: instant, items: [] }
      groups.set(day, group)
    }
    group.items.push(item)
  }
  return [...groups.values()]
}
