export const chargeKeys = {
  sources: () => ['charges', 'measurement-sources'] as const,
  installations: () => ['charger-installations'] as const,
  unassigned: () => ['charges', 'unassigned-measurements'] as const,
  // Every list and every charge of every vehicle: what a change of the costs touches.
  all: () => ['charges'] as const,
  details: () => ['charge'] as const,
  // Every list of a vehicle, whatever the period: where a charge may already be.
  lists: (vehicle: string) => ['charges', vehicle] as const,
  list: (vehicle: string, from?: string, to?: string, place?: string, type?: 'AC' | 'DC') =>
    ['charges', vehicle, from ?? null, to ?? null, place ?? null, ...(type ? [type] : [])] as const,
  detail: (vehicle: string, id: string) => ['charge', vehicle, id] as const,
  // A statement, under every charge (what changes them changes it), apart from the
  // lists, whose pages the details read.
  statement: (vehicle: string, place: string, from: string, to: string) =>
    ['charges', 'statement', vehicle, place, from, to] as const,
  // Every statement: what a reading of a place's meter changes.
  statements: () => ['charges', 'statement'] as const,
  // The charge in progress, apart from the lists: it is no event of theirs.
  inProgress: (vehicle: string) => ['charge-in-progress', vehicle] as const,
  // The entered costs no charge takes.
  orphans: () => ['charge-costs', 'orphans'] as const,
  // The charges an orphaned cost may be attached to: one page, apart from the lists,
  // whose pages the details read.
  allCandidates: () => ['charge-candidates'] as const,
  candidates: (vehicle: string, from: string, to: string) =>
    ['charge-candidates', vehicle, from, to] as const,
}
