import { describe, expect, it } from 'vitest'
import {
  maxIdleBeforeSleep,
  minIdleBeforeSleep,
  validate,
} from '@/features/edit-vehicle-sleep/model/sleep'

describe('sleep validation', () => {
  it.each([
    ['empty: default', '', { body: { idle_before_sleep_minutes: null }, issue: null }],
    ['blank: default', '   ', { body: { idle_before_sleep_minutes: null }, issue: null }],
    [
      'minimum',
      String(minIdleBeforeSleep),
      { body: { idle_before_sleep_minutes: minIdleBeforeSleep }, issue: null },
    ],
    ['typical', ' 10 ', { body: { idle_before_sleep_minutes: 10 }, issue: null }],
    [
      'maximum',
      String(maxIdleBeforeSleep),
      { body: { idle_before_sleep_minutes: maxIdleBeforeSleep }, issue: null },
    ],
    ['below minimum', '2', { body: null, issue: 'outOfRange' }],
    ['zero', '0', { body: null, issue: 'outOfRange' }],
    ['negative', '-5', { body: null, issue: 'outOfRange' }],
    ['above maximum', '31', { body: null, issue: 'outOfRange' }],
    ['decimal', '10.5', { body: null, issue: 'invalid' }],
    ['letters', 'ten', { body: null, issue: 'invalid' }],
  ])('%s', (_, input, want) => {
    expect(validate(input)).toEqual(want)
  })
})
