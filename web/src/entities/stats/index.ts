export { fetchConsumptionFactors, fetchParked, fetchStats, type StatsQuery } from './api/statsApi'
export { statsKeys } from './model/queryKeys'
export type {
  Bucket,
  ConsumptionFactor,
  ConsumptionFactors,
  Parked,
  ParkedStop,
  PeriodStats,
  Stats,
} from './model/Stats'
export { bandOf, type DistanceBand } from './model/bands'
