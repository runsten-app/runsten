import { api, unwrap } from '@/shared/api'
import type { Bucket, ConsumptionFactors, Parked, Stats } from '../model/Stats'

// StatsQuery is a period (RFC 3339 instants, either open), the IANA time zone of its
// days, and its split; without bucket, the totals only. place counts the charges of one
// group of charges_by_place only.
export type StatsQuery = {
  from?: string
  to?: string
  tz: string
  bucket?: Bucket
  place?: string
  type?: 'AC' | 'DC'
}

export function fetchStats(vehicle: string, query: StatsQuery): Promise<Stats> {
  return unwrap(api.GET('/vehicles/{vehicle}/stats', { params: { path: { vehicle }, query } }))
}

// fetchParked lists the stops of a period (RFC 3339 instants, either open), newest first:
// the parked intervals the statistics sum.
export function fetchParked(
  vehicle: string,
  query: { from?: string; to?: string },
): Promise<Parked> {
  return unwrap(api.GET('/vehicles/{vehicle}/parked', { params: { path: { vehicle }, query } }))
}

// fetchConsumptionFactors tells what weighed on the consumption of a period (RFC 3339
// instants, either open), against the vehicle's usual conditions: computed on each read
// from its trips of the 24 months before the period's end.
export function fetchConsumptionFactors(
  vehicle: string,
  query: { from?: string; to?: string },
): Promise<ConsumptionFactors> {
  return unwrap(
    api.GET('/vehicles/{vehicle}/consumption-factors', { params: { path: { vehicle }, query } }),
  )
}
