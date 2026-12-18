import type { components } from '@/shared/api'

export type Charge = components['schemas']['Charge']
export type ChargePage = components['schemas']['PageCharge']
// A charge not over yet: not an event of the lists, read apart.
export type ChargeInProgress = components['schemas']['ChargeInProgress']
export type ChargeType = NonNullable<Charge['type']>
// The charges at a place over a month or a quarter, for a refund by the kWh.
export type ChargeStatement = components['schemas']['ChargeStatement']
export type StatementCharge = components['schemas']['StatementCharge']
export type StatementMeter = components['schemas']['StatementMeter']
export type Cost = components['schemas']['Cost']
export type EnteredCost = components['schemas']['EnteredCost']
export type OrphanCost = components['schemas']['Orphan']
export type ReceiptPreview = components['schemas']['ReceiptPreview']
export type ReceiptPreviewItem = components['schemas']['ReceiptPreviewItem']
export type ReceiptMatchStatus = ReceiptPreviewItem['status']
export type ReceiptLine = components['schemas']['ReceiptLine']
export type ReceiptCandidate = components['schemas']['ReceiptCandidate']
export type ReceiptExistingCost = components['schemas']['ReceiptExistingCost']
export type ReceiptInvalidRow = components['schemas']['ReceiptInvalidRow']
export type ReceiptApplyItem = components['schemas']['ReceiptApplyItem']
export type ReceiptApplyResult = components['schemas']['ReceiptApplyResult']
export type MeasurementEdit = components['schemas']['MeasurementEdit']
export type MeasurementOption = components['schemas']['MeasurementOption']
