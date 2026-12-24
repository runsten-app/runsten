export {
  deleteVehicle,
  fetchVariants,
  fetchVehicle,
  fetchVehicles,
  fetchVehicleState,
  readingsCsvPath,
  setVehicleAlias,
  setVehicleModel,
  setVehiclePicture,
  setCapacityWhenNew,
  setVehicleSleep,
  vehiclePicturePath,
} from './api/vehicleApi'
export {
  collectionState,
  collectorStoppedAfter,
  keySharedFor,
  needsAttention,
  notGrantedFor,
  streamHeldFor,
  type Collection,
  type CollectionFailure,
  type CollectionState,
  type FailureKind,
} from './model/collection'
export {
  detailsStaleAfter,
  isStale,
  lastReport,
  reportLateAfter,
  silentAfter,
  staleAfter,
  type Headline,
} from './model/freshness'
export { vehicleLabel, vehicleLabels, vehicleTitle } from './model/label'
export { vehicleMode, type Mode } from './model/mode'
export {
  openings,
  type Doors,
  type OpenItem,
  type Opening,
  type OpeningName,
  type Openings,
  type Windows,
} from './model/openings'
export { vehicleKeys } from './model/queryKeys'
export type {
  AliasChoice,
  Cable,
  ChargingStatus,
  CurrentChargeType,
  Connection,
  Engine,
  Model,
  ModelChoice,
  Sheet,
  SleepChoice,
  Reading,
  Sleep,
  SoftwareUpdate,
  UpdateStatus,
  SourceLevel,
  State,
  VariantOption,
  Vehicle,
} from './model/Vehicle'
export { default as ReadingItem } from './ui/ReadingItem.vue'
export { default as OpeningsSummary } from './ui/OpeningsSummary.vue'
export { default as ReadingProvenance } from './ui/ReadingProvenance.vue'
export { default as VehiclePicture } from './ui/VehiclePicture.vue'
export { default as VehicleSheet } from './ui/VehicleSheet.vue'
