import type { Charge, MeasurementEdit } from '@/entities/charge'

export function validate(charge: Charge, draft: string): MeasurementEdit | undefined {
  const value = draft.trim().replace(',', '.')
  if (!/^\d{1,9}(\.\d{1,3})?$/.test(value)) return
  return measurementEdit(
    charge,
    'save',
    '',
    Number(value),
    10 ** -(value.split('.')[1]?.length ?? 0),
  )
}

export function measurementEdit(
  charge: Charge,
  action: MeasurementEdit['action'],
  id: string,
  kwh: number | null = null,
  resolution: number | null = null,
): MeasurementEdit {
  return {
    action,
    id,
    kwh,
    resolution_kwh: resolution,
    started_after: charge.start.after,
    ended_before: charge.end.before,
    place: charge.place?.id ?? '',
  }
}
