export const refuelKeys = {
  // Every list of every vehicle: what a change of the costs touches.
  all: () => ['refuels'] as const,
  list: (vehicle: string, from?: string, to?: string) =>
    ['refuels', vehicle, from ?? null, to ?? null] as const,
  // The entered costs no refuel takes.
  orphans: () => ['refuel-costs', 'orphans'] as const,
  // The refuels an orphaned cost may be attached to: one page, apart from the lists.
  allCandidates: () => ['refuel-candidates'] as const,
  candidates: (vehicle: string, from: string, to: string) =>
    ['refuel-candidates', vehicle, from, to] as const,
}
