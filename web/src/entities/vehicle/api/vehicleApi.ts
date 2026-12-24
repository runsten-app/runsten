import { api, downloadPath, unwrap } from '@/shared/api'
import type {
  AliasChoice,
  ModelChoice,
  SleepChoice,
  State,
  VariantOption,
  Vehicle,
} from '../model/Vehicle'

export async function fetchVehicles(): Promise<Vehicle[]> {
  return (await unwrap(api.GET('/vehicles'))).items
}

export function fetchVehicle(vehicle: string): Promise<Vehicle> {
  return unwrap(api.GET('/vehicles/{vehicle}', { params: { path: { vehicle } } }))
}

export function fetchVehicleState(vehicle: string): Promise<State> {
  return unwrap(api.GET('/vehicles/{vehicle}/state', { params: { path: { vehicle } } }))
}

export async function fetchVariants(vehicle: string): Promise<VariantOption[]> {
  return (await unwrap(api.GET('/vehicles/{vehicle}/variants', { params: { path: { vehicle } } })))
    .items
}

export function setVehicleModel(vehicle: string, choice: ModelChoice): Promise<Vehicle> {
  return unwrap(
    api.PUT('/vehicles/{vehicle}/model', { params: { path: { vehicle } }, body: choice }),
  )
}

export function setVehicleAlias(vehicle: string, alias: AliasChoice): Promise<Vehicle> {
  return unwrap(
    api.PUT('/vehicles/{vehicle}/alias', { params: { path: { vehicle } }, body: alias }),
  )
}

export function setCapacityWhenNew(vehicle: string, kwh: number | null): Promise<Vehicle> {
  return unwrap(
    api.PUT('/vehicles/{vehicle}/capacity-when-new', {
      params: { path: { vehicle } },
      body: { capacity_when_new_kwh: kwh },
    }),
  )
}

export function setVehicleSleep(vehicle: string, sleep: SleepChoice): Promise<Vehicle> {
  return unwrap(
    api.PUT('/vehicles/{vehicle}/sleep', { params: { path: { vehicle } }, body: sleep }),
  )
}

// deleteVehicle deletes the vehicle with its whole history; its connection stays.
export async function deleteVehicle(vehicle: string): Promise<void> {
  await unwrap(api.DELETE('/vehicles/{vehicle}', { params: { path: { vehicle } } }))
}

export function setVehiclePicture(vehicle: string, file: File | null): Promise<Vehicle> {
  const params = { path: { vehicle } }
  if (!file) return unwrap(api.DELETE('/vehicles/{vehicle}/picture', { params }))
  return unwrap(
    api.PUT('/vehicles/{vehicle}/picture', {
      params,
      // The generated binary schema is a string. Send the original bytes.
      body: file as unknown as string,
      bodySerializer: () => file,
      headers: { 'Content-Type': 'application/octet-stream' },
    }),
  )
}

// vehiclePicturePath is where the browser loads the vehicle's picture: the API relays it,
// so that the browser calls no third party.
export function vehiclePicturePath(vehicle: string, version?: string | null): string {
  return downloadPath(`/vehicles/${encodeURIComponent(vehicle)}/picture`, {
    v: version ?? undefined,
  })
}

// readingsCsvPath is where the browser downloads every value the vehicle reported within
// a period, as a CSV file.
export function readingsCsvPath(vehicle: string, query: { from: string; to: string }): string {
  return downloadPath(`/vehicles/${encodeURIComponent(vehicle)}/readings.csv`, query)
}
