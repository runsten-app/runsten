import { api, unwrap } from '@/shared/api'
import type { components } from '@/shared/api'
import type { MeasurementEdit } from '../model/Charge'

export async function editMeasurement(
  vehicle: string,
  id: string,
  body: MeasurementEdit,
): Promise<void> {
  await unwrap(
    api.POST('/vehicles/{vehicle}/charges/{id}/measurements', {
      params: { path: { vehicle, id } },
      body,
    }),
  )
}

export function fetchUnassigned(cursor?: string) {
  return unwrap(api.GET('/charging-measurements/unassigned', { params: { query: { cursor } } }))
}

export function fetchMeasurementSources() {
  return unwrap(api.GET('/charging-measurements/sources'))
}

export function fetchInstallations() {
  return unwrap(api.GET('/charger-installations'))
}
export function changeInstallation(body: components['schemas']['InstallationChange']) {
  return unwrap(api.POST('/charger-installations', { body }))
}
