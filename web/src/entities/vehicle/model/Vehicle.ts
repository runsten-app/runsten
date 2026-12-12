import type { components } from '@/shared/api'

export type Vehicle = components['schemas']['Vehicle']
export type Connection = components['schemas']['Connection']
export type State = components['schemas']['State']
export type Model = components['schemas']['Model']
// Sheet is what the vehicle is beyond its model, as its source tells it.
export type Sheet = components['schemas']['Sheet']
// VariantOption is a variant a vehicle may be, with where the catalog has its figures from.
export type VariantOption = components['schemas']['VariantOption']
export type SourceLevel = VariantOption['levels']['gross_kwh']
// ModelChoice is what the user says of the model: null goes back to the recognition.
export type ModelChoice = components['schemas']['VehicleModelUpdate']
// AliasChoice is the name the user gives the vehicle: null removes it.
export type AliasChoice = components['schemas']['VehicleAlias']
// SleepChoice is the idle time before a Tesla's sleep window: null resets it to the default.
export type SleepChoice = components['schemas']['VehicleSleep']

// Reading is one value of the state and when it was read: it held at fetched_at and again
// at checked_at.
export type Reading<T = unknown> = Omit<components['schemas']['ReadingFloat64'], 'value'> & {
  value: T
}

export type ChargingStatus = components['schemas']['ReadingChargingStatus']['value']
export type Cable = components['schemas']['ReadingCable']['value']
export type CurrentChargeType = components['schemas']['ReadingCurrentChargeType']['value']
export type Engine = components['schemas']['ReadingEngine']['value']
export type Sleep = components['schemas']['ReadingSleep']['value']
export type SoftwareUpdate = components['schemas']['SoftwareUpdate']
export type UpdateStatus = SoftwareUpdate['status']
