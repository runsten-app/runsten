import type { Bounds } from '@/shared/lib'
import type { Trip } from './Trip'

// tripTimes is when a trip started and ended, as precisely as known: the exact times of
// the recording that completes it, when one does, else its own bounds.
export function tripTimes(trip: Trip): { start: Bounds; end: Bounds } {
  const c = trip.completion
  if (!c) return { start: trip.start, end: trip.end }
  return { start: { after: c.start, before: c.start }, end: { after: c.end, before: c.end } }
}
