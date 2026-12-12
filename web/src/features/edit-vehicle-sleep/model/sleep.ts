import type { SleepChoice } from '@/entities/vehicle'

// The API's bounds of the idle time before a Tesla's sleep window, in whole minutes
// (api.MinIdleBeforeSleepMinutes, api.MaxIdleBeforeSleepMinutes).
export const minIdleBeforeSleep = 3
export const maxIdleBeforeSleep = 30
export const defaultIdleBeforeSleep = 3

export type SleepIssue = 'invalid' | 'outOfRange'

// sleepField is the ID of a vehicle's sleep idle field, which the error summary leads to.
export const sleepField = (vehicle: string) => `vehicle-${vehicle}-sleep-idle`

// validate checks the minutes typed as the API does, and builds the body: an empty field
// resets the idle time to the default (null).
export function validate(text: string): { body: SleepChoice | null; issue: SleepIssue | null } {
  const trimmed = text.trim()
  if (trimmed === '') return { body: { idle_before_sleep_minutes: null }, issue: null }
  if (!/^-?\d+$/.test(trimmed)) return { body: null, issue: 'invalid' }
  const minutes = Number(trimmed)
  if (
    !Number.isSafeInteger(minutes) ||
    minutes < minIdleBeforeSleep ||
    minutes > maxIdleBeforeSleep
  )
    return { body: null, issue: 'outOfRange' }
  return { body: { idle_before_sleep_minutes: minutes }, issue: null }
}
