import type { Charge, ChargeInProgress } from './Charge'

// chargeAt tells whether a charge belongs to a group of the statistics' charges by place,
// as the API's place parameter names it: its place's ID, outside (no place, and a
// position or set outside by hand) or no_position (neither).
export function chargeAt(c: Charge | ChargeInProgress, place: string): boolean {
  const byHand = 'place_origin' in c && c.place_origin === 'hand'
  if (place === 'elsewhere') return !c.place
  if (place === 'outside') return (!!c.position || byHand) && !c.place
  if (place === 'no_position') return !c.position && !byHand && !c.place
  return c.place?.id === place
}
