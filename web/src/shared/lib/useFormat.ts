import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { intlLocale, isLocale, localeChosen } from '@/shared/i18n'
import {
  formatCalendarDay,
  formatCalendarMonth,
  formatCalendarRange,
  formatWeek,
  countryName,
  countryOptions,
  monthName,
  weekdayName,
} from './calendar-names'
import { formatCoordinates, type Position } from './coordinates'
import { formatAge, formatBucket, formatDateTime } from './date-format'
import { hourCycle, withHourCycle } from './hour-cycle'
import {
  dayKey,
  formatBounds,
  formatDay,
  formatDays,
  formatDuration,
  formatTime,
  formatTotalDuration,
  honestDuration,
  totalDurationBounds,
  type Bounds,
} from './event-time'
import {
  currencyUnit,
  formatAmount,
  formatAmounts,
  closeBounds,
  formatMajor,
  nearAmounts,
  type Amounts,
} from './money-format'
import {
  formatDistance,
  formatQuantity,
  formatQuantityRange,
  formatSignedPercent,
  formatSignedQuantity,
  type Unit,
} from './number-format'
import {
  currencyName,
  currencySymbol,
  formatPricePerKwh,
  formatPricePerLitre,
  type CurrencyUnit,
} from './price-format'
import type { Bucket } from './stats-period'

// Spoken is a text, and the words a screen reader is given for it when they differ: a
// range of amounts is read "from €5.24 to €5.79", not "5.24 dash 5.79".
export type Spoken = { text: string; spoken: string }

// ChargeCost is what a charge's cost needs to be shown: the API's, its currency a code.
type ChargeCost = Amounts & { currency: string }

// useFormat binds the formats to the chosen language and clock, and shows a missing value as
// "Unknown": never 0, never blank.
export function useFormat() {
  const { t, locale } = useI18n()
  const intl = computed(() =>
    withHourCycle(
      isLocale(locale.value)
        ? intlLocale(locale.value, navigator.languages, localeChosen.value)
        : locale.value,
      hourCycle.value,
    ),
  )
  const unknown = () => t('common.unknown')
  // amounts shows the bounds of a cost; unknown without them or without a currency.
  function amounts(a: Amounts | null, c: CurrencyUnit | null): Spoken {
    if (!a || !c) return { text: unknown(), spoken: unknown() }
    const { text, min, max } = formatAmounts(a, c, intl.value)
    return { text, spoken: min === max ? text : t('cost.range', { min, max }) }
  }
  return {
    unknown,
    distance: (v: number | null | undefined) => formatDistance(v ?? null, intl.value) ?? unknown(),
    quantity: (v: number | null | undefined, unit: Unit, digits?: number) =>
      formatQuantity(v ?? null, unit, intl.value, digits) ?? unknown(),
    // quantityRange shows bounds in their unit ("44–52 km/h"); without the upper one,
    // "at least" the lower.
    quantityRange: (min: number, max: number | null, unit: Unit) =>
      max === null
        ? t('common.atLeastValue', { value: formatQuantity(min, unit, intl.value) ?? '' })
        : formatQuantityRange(min, max, unit, intl.value),
    age: (iso: string, now: number) => formatAge(iso, now, intl.value),
    dateTime: (iso: string, now: number) => formatDateTime(iso, now, intl.value),
    coordinates: (p: Position | null | undefined) => (p ? formatCoordinates(p) : unknown()),
    // change shows a value before and after ("62% → 54.5%"), each unknown on its own.
    change: (from: number | null, to: number | null, unit: Unit) =>
      from === null && to === null
        ? unknown()
        : `${formatQuantity(from, unit, intl.value) ?? unknown()} → ${formatQuantity(to, unit, intl.value) ?? unknown()}`,
    day: (iso: string) => formatDay(iso, intl.value),
    dayKey: (iso: string) => dayKey(iso),
    bounds: (b: Bounds, day?: string) => formatBounds(b, intl.value, day),
    time: (iso: string, day?: string) => formatTime(iso, intl.value, day),
    duration: (start: Bounds, end: Bounds) =>
      formatDuration(honestDuration(start, end), intl.value),
    // days shows how long a state lasted, in days beyond one; without a max, at least.
    days: (d: { min: number; max: number | null }) =>
      formatDays(d, intl.value, (s) => t('common.atLeastValue', { value: s })),
    // totalDuration shows a sum of durations, in seconds as the API gives it.
    totalDuration: (s: { min: number; max: number }) =>
      formatTotalDuration({ min: s.min * 1000, max: s.max * 1000 }, intl.value),
    // totalDurationBounds shows the same sum as its two bounds, null when they are one.
    totalDurationBounds: (s: { min: number; max: number }) => {
      const b = totalDurationBounds({ min: s.min * 1000, max: s.max * 1000 })
      const one = (ms: number) => formatTotalDuration({ min: ms, max: ms }, intl.value)
      return b && { min: one(b.min), max: one(b.max) }
    },
    bucket: (iso: string, b: Bucket) => formatBucket(iso, b, intl.value),
    // calendarDay shows a day of the calendar (YYYY-MM-DD), such as a tariff's valid_from.
    calendarDay: (day: string) => formatCalendarDay(day, intl.value),
    // calendarMonth names the month of a day; calendarRange shows two days as one range.
    calendarMonth: (day: string) => formatCalendarMonth(day, intl.value),
    calendarRange: (from: string, to: string) => formatCalendarRange(from, to, intl.value),
    // list joins words as the language does ("a, b and c").
    list: (words: string[]) =>
      new Intl.ListFormat(intl.value, { type: 'conjunction' }).format(words),
    // number shows a count or an index, with at most digits decimals (the cycles).
    number: (v: number, digits?: number) =>
      new Intl.NumberFormat(
        intl.value,
        digits === undefined ? undefined : { maximumFractionDigits: digits },
      ).format(v),
    // signedPercent shows a whole percent with its sign, never clamped: a bias of the
    // method shows as one.
    signedPercent: (v: number | null) =>
      v === null ? unknown() : formatSignedPercent(v, intl.value),
    // signedQuantity shows a change in its unit with its sign, none when it rounds to 0;
    // without its unit, the number alone (a range's low end).
    signedQuantity: (v: number, unit: Unit, withUnit?: boolean) =>
      formatSignedQuantity(v, unit, intl.value, withUnit),
    price: (v: number, c: CurrencyUnit | null) => formatPricePerKwh(v, c, intl.value),
    pricePerLitre: (v: number, c: CurrencyUnit) => formatPricePerLitre(v, c, intl.value),
    // amount shows an amount in minor units; majorAmount one in major units (a chart's).
    amount: (minor: number, c: CurrencyUnit) => formatAmount(minor, c, intl.value),
    majorAmount: (major: number, c: CurrencyUnit) => formatMajor(major, c, intl.value),
    amounts,
    // chargeCost shows the cost of a charge. Exactly 0 is free (an entered 0, or a tariff
    // at 0 over the whole charge): a true zero, not an unknown. Sums stay amounts.
    chargeCost: (c: ChargeCost | null): Spoken => {
      if (c && c.max_minor === 0) return { text: t('cost.free'), spoken: t('cost.free') }
      return amounts(c, c && currencyUnit(c.currency))
    },
    // estimate shows a cost estimated from an average price, a trip's: one amount when
    // its bounds are close (nearAmounts), else the range.
    estimate: (a: Amounts | null, currency: string | null): Spoken =>
      amounts(a && nearAmounts(a), currency ? currencyUnit(currency) : null),
    // priceRange shows the bounds of an average price per kWh as estimate does an amount,
    // rounded as an average (formatPricePerKwh).
    priceRange: (p: { min: number; max: number }, currency: string): Spoken => {
      const c = currencyUnit(currency)
      if (p.max - p.min <= closeBounds * p.min) {
        const one = formatPricePerKwh((p.min + p.max) / 2, c, intl.value, true)
        return { text: one, spoken: one }
      }
      const [min, max] = [
        formatPricePerKwh(p.min, c, intl.value, true),
        formatPricePerKwh(p.max, c, intl.value, true),
      ]
      return { text: `${min} – ${max}`, spoken: t('cost.range', { min, max }) }
    },
    week: (monday: string) => formatWeek(monday, intl.value),
    country: (code: string) => countryName(code, intl.value),
    countryOptions: (codes: readonly string[]) => countryOptions(codes, intl.value),
    currencyName: (code: string) => currencyName(code, intl.value),
    currencySymbol: (code: string) => currencySymbol(code, intl.value),
    // weekday names a day of the week, 0 for Monday; month a month, 1 to 12.
    weekday: (i: number, style?: 'long' | 'short') => weekdayName(i, intl.value, style),
    month: (m: number, style?: 'long' | 'short') => monthName(m, intl.value, style),
    // importedFrom names the application an event was imported from, each known one in
    // full (the i18n lint sees every key); another keeps the API's name.
    importedFrom: (source: string) => {
      switch (source) {
        case 'aximote':
          return t('event.importedFrom.aximote')
        case 'volvo_csv':
          return t('event.importedFrom.volvoCsv')
        case 'volvo_data_portal':
          return t('event.importedFrom.volvoDataPortal')
        case 'teslamate':
          return t('event.importedFrom.teslamate')
        case 'aaos_logging':
          return t('event.importedFrom.aaosLogging')
        case 'vw_data_act':
          return t('event.importedFrom.vwDataAct')
        case 'bmw':
          return t('event.importedFrom.bmw')
        default:
          return t('event.importedFrom.other', { source })
      }
    },
    // completedBy names the application whose recording completes a trip Runsten read,
    // as importedFrom does.
    completedBy: (source: string) => {
      switch (source) {
        case 'aximote':
          return t('event.completedBy.aximote')
        case 'volvo_csv':
          return t('event.completedBy.volvoCsv')
        case 'volvo_data_portal':
          return t('event.completedBy.volvoDataPortal')
        case 'teslamate':
          return t('event.completedBy.teslamate')
        case 'aaos_logging':
          return t('event.completedBy.aaosLogging')
        default:
          return t('event.completedBy.other', { source })
      }
    },
  }
}
