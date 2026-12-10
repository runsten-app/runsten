import { describe, expect, it } from 'vitest'
import { groupByDay } from '@/shared/lib'

// An event seen 5 minutes after its last reading at rest.
const at = (before: string) => ({
  start: { after: new Date(Date.parse(before) - 5 * 60_000).toISOString(), before },
})

describe('groupByDay', () => {
  it('splits by the day each event is dated on, in order', () => {
    const a = at('2026-09-28T16:35:00Z')
    const b = at('2026-09-28T06:55:00Z')
    const c = at('2026-09-27T22:30:00Z')
    expect(groupByDay([a, b, c], 'UTC')).toEqual([
      { day: '2026-09-28', at: a.start.before, items: [a, b] },
      { day: '2026-09-27', at: c.start.before, items: [c] },
    ])
    // 22:30 UTC on the 27th is the 28th in Stockholm.
    expect(groupByDay([a, b, c], 'Europe/Stockholm').map((g) => g.day)).toEqual(['2026-09-28'])
  })

  // #565: out of reach overnight, last read at rest in the evening, first seen driving in
  // the morning: the morning's trip.
  it('dates an event by its start.before, not its start.after', () => {
    const morning = { start: { after: '2026-12-06T22:49:04Z', before: '2026-12-07T05:58:34Z' } }
    expect(groupByDay([morning], 'Europe/Berlin')).toEqual([
      { day: '2026-12-07', at: morning.start.before, items: [morning] },
    ])
  })

  it('has no group without events', () => expect(groupByDay([])).toEqual([]))
})
