import type { components } from '@/shared/api'

export type Charge = components['schemas']['Charge']
export type ChargePage = components['schemas']['PageCharge']
// A charge not over yet: not an event of the lists, read apart.
export type ChargeInProgress = components['schemas']['ChargeInProgress']
export type ChargeType = NonNullable<Charge['type']>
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
