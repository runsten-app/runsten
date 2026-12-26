export type CurrencyUnit = { code: string; minor_digits: number }

// A price per kWh has more decimals than an amount (0.1356 €), up to the API's 5.
const priceDigits = 5

// formatPricePerKwh shows a price per kWh in the account's currency, with at least the
// currency's own decimals ("0.20 €/kWh", "0.2142 €/kWh"). Without a currency, a number.
// A price typed by the user (a tariff's) keeps every decimal it was typed with; an
// average computed from charges (average) one decimal past the currency's at most
// ("0.826 €/kWh", not "0.82609 €/kWh"): more would read as noise, or as a value set.
export function formatPricePerKwh(
  price: number,
  currency: CurrencyUnit | null,
  locale: string,
  average = false,
): string {
  const n = new Intl.NumberFormat(locale, {
    ...(currency ? { style: 'currency', currency: currency.code } : {}),
    minimumFractionDigits: currency?.minor_digits ?? 0,
    // Without a currency, as many as the euro's.
    maximumFractionDigits: average ? (currency?.minor_digits ?? 2) + 1 : priceDigits,
  }).format(price)
  return `${n}/kWh`
}

// currencySymbol is the currency as Intl writes it next to an amount ("€", "SEK").
export function currencySymbol(code: string, locale: string): string {
  const parts = new Intl.NumberFormat(locale, { style: 'currency', currency: code })
  return parts.formatToParts(0).find((p) => p.type === 'currency')?.value ?? code
}

// currencyName names a currency in the language ("euro", "Euro", "euro").
export function currencyName(code: string, locale: string): string {
  return new Intl.DisplayNames([locale], { type: 'currency' }).of(code) ?? code
}

// formatPricePerLitre shows what a litre of fuel cost, computed from a receipt's amount:
// one decimal past the currency's at most ("€1.849/l"), as an average per kWh.
export function formatPricePerLitre(price: number, currency: CurrencyUnit, locale: string): string {
  const n = new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: currency.code,
    minimumFractionDigits: currency.minor_digits,
    maximumFractionDigits: currency.minor_digits + 1,
  }).format(price)
  return `${n}/l`
}
