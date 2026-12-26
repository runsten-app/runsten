import { api, unwrap } from '@/shared/api'
import type { CurrencyCode, FuelEstimatesUpdate, Settings } from '../model/Settings'

export function fetchSettings(): Promise<Settings> {
  return unwrap(api.GET('/settings'))
}

export function setCurrency(currency: CurrencyCode): Promise<Settings> {
  return unwrap(api.PUT('/settings', { body: { currency } }))
}

export function setFuelEstimates(body: FuelEstimatesUpdate): Promise<Settings> {
  return unwrap(api.PUT('/settings/fuel-estimates', { body }))
}
