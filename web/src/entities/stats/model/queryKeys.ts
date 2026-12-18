import type { StatsQuery } from '../api/statsApi'

export const statsKeys = {
  // The statistics of every vehicle.
  every: () => ['stats'] as const,
  all: (vehicle: string) => ['stats', vehicle] as const,
  period: (vehicle: string, q: StatsQuery) =>
    [
      'stats',
      vehicle,
      q.from ?? null,
      q.to ?? null,
      q.tz,
      q.bucket ?? null,
      q.place ?? null,
      ...(q.type ? [q.type] : []),
    ] as const,
  // Under the vehicle's statistics: what refreshes them refreshes the stops too.
  parked: (vehicle: string, from?: string, to?: string) =>
    ['stats', vehicle, 'parked', from ?? null, to ?? null] as const,
  // Under them too: the factors are fitted on the same trips.
  factors: (vehicle: string, from?: string, to?: string) =>
    ['stats', vehicle, 'factors', from ?? null, to ?? null] as const,
}
