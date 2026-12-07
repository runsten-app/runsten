import { describe, expect, it } from 'vitest'
import { groupByDay } from '@/shared/lib'

const at = (before: string, after = before) => ({ start: { after, before } })

describe('groupByDay', () => {
  it('splits by the day each event had certainly started on, in order', () => {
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

  it('places an overnight start bound on start.after by default and start.before when selected', () => {
    const overnight = at('2026-09-28T05:58:00Z', '2026-09-27T22:49:00Z')
    expect(groupByDay([overnight], 'UTC')).toEqual([
      { day: '2026-09-27', at: '2026-09-27T22:49:00Z', items: [overnight] },
    ])
    expect(groupByDay([overnight], 'UTC', (e) => e.start.before)).toEqual([
      { day: '2026-09-28', at: '2026-09-28T05:58:00Z', items: [overnight] },
    ])
  })

  it('merges non-adjacent items on the same day into a single group', () => {
    const later = at('2026-09-28T16:35:00Z')
    const importedPrevDay = at('2026-09-27T23:00:00Z')
    const overnight = at('2026-09-28T05:58:00Z', '2026-09-27T22:49:00Z')
    expect(groupByDay([later, importedPrevDay, overnight], 'UTC', (e) => e.start.before)).toEqual([
      { day: '2026-09-28', at: later.start.before, items: [later, overnight] },
      { day: '2026-09-27', at: importedPrevDay.start.before, items: [importedPrevDay] },
    ])
  })

  it('has no group without events', () => expect(groupByDay([])).toEqual([]))
})
