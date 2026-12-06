import { api, unwrap } from '@/shared/api'
import type { CurrencyCode, Settings } from '../model/Settings'

export function fetchSettings(): Promise<Settings> {
  return unwrap(api.GET('/settings'))
}

export function setCurrency(currency: CurrencyCode): Promise<Settings> {
  return unwrap(api.PUT('/settings', { body: { currency } }))
}

// setAddresses turns the addresses of the account's positions on or off, the currency
// left as it is.
export function setAddresses(enabled: boolean): Promise<Settings> {
  return unwrap(api.PUT('/settings', { body: { addresses: { enabled } } }))
}
