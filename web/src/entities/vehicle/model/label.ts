import type { Vehicle } from './Vehicle'

type Labelled = Pick<Vehicle, 'id' | 'vin' | 'alias' | 'model' | 'sheet'>

// vehicleLabel names a vehicle as its driver knows it: the alias they gave it in Runsten,
// else the name they gave it in its vendor's app (a Tesla's), else its recognized variant,
// else its family, with the model year when known; the VIN until the details are read.
export function vehicleLabel(v: Pick<Vehicle, 'vin' | 'alias' | 'model' | 'sheet'>): string {
  if (v.alias) return v.alias
  if (v.sheet?.name) return v.sheet.name
  const name = v.model.variant?.name ?? v.model.family
  if (name === null) return v.vin
  return v.model.model_year === null ? name : `${name} · ${v.model.model_year}`
}

// vehicleTitle names a vehicle in two lines, as the head of its page sets them: its name,
// large (the alias, else its vendor's name, else its family, else the VIN), and under it
// what the name leaves out, its model and year (the variant without its family's words,
// which the name already says). The model is null when there is nothing more to say.
export function vehicleTitle(v: Pick<Vehicle, 'vin' | 'alias' | 'model' | 'sheet'>): {
  name: string
  model: string | null
} {
  const family = v.model.family
  const variant = v.model.variant?.name ?? null
  const named = v.alias ?? v.sheet?.name ?? null
  const name = named ?? family ?? variant ?? v.vin
  let rest = named ? (variant ?? family) : variant
  if (!named && rest && family && rest.startsWith(`${family} `))
    rest = rest.slice(family.length + 1)
  if (rest === name) rest = null
  const year = v.model.model_year
  if (year === null || name === v.vin) return { name, model: rest }
  return { name, model: rest ? `${rest} · ${year}` : String(year) }
}

// serialDigits of the VIN tell apart two vehicles of the same model: the serial number.
const serialDigits = 6

// vehicleLabels labels the vehicles of an account, by ID. Two vehicles of the same model
// would read alike: both then end with the last characters of their VIN.
export function vehicleLabels(vehicles: readonly Labelled[]): Map<string, string> {
  const labels = vehicles.map(vehicleLabel)
  const alike = (label: string) => labels.indexOf(label) !== labels.lastIndexOf(label)
  return new Map(
    vehicles.map((v) => {
      const label = vehicleLabel(v)
      return [v.id, alike(label) ? `${label} · ${v.vin.slice(-serialDigits)}` : label]
    }),
  )
}
