// A Credit is a provider's, shown near what it gave: its text, linking to url when set.
export type Credit = { text: string; url: string | null }

// An AddressSource is the data a geocoder found an address in, and the attribution its
// licence requires near the address (start_address_source of a trip, address_source of a
// charge…).
export type AddressSource = { attribution: string; url?: string | null }

// Only http(s) links: the API relays what the geocoder tells.
const link = (url: string | null | undefined) =>
  url && URL.canParse(url) && ['http:', 'https:'].includes(new URL(url).protocol) ? url : null

// addressCredits are the credits of the addresses shown: the geocoder's own (Powered by
// Geoapify), then each source's once, in the order shown; none when no address shown
// came from the geocoder (none at all, at places only, or an imported event's names).
export function addressCredits(
  geocoder: Credit | null | undefined,
  sources: readonly (AddressSource | null | undefined)[],
): Credit[] {
  const seen = new Map<string, Credit>()
  for (const s of sources)
    if (s?.attribution && !seen.has(s.attribution))
      seen.set(s.attribution, { text: s.attribution, url: link(s.url) })
  if (!seen.size) return []
  return [...(geocoder ? [{ text: geocoder.text, url: link(geocoder.url) }] : []), ...seen.values()]
}
