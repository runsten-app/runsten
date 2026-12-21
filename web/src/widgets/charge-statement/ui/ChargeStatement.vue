<script setup lang="ts">
import { computed, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import type { StatementCharge } from '@/entities/charge'
import { vehicleLabel } from '@/entities/vehicle'
import { useSettings } from '@/features/edit-settings'
import { useVehicle } from '@/features/select-vehicle'
import {
  amountMinor,
  statementBounds,
  statementDays,
  useChargeStatement,
  usePeriodLabel,
  type StatementPeriod,
} from '@/features/view-charge-statement'
import { datedAt, dayKey, useFormat } from '@/shared/lib'

// ChargeStatement is the charges at a place over a month or a quarter as a page to print,
// or to save as PDF from the browser: for an employer who refunds the charging of a
// company car at home by the kWh. Oldest first, each with the energy drawn from the grid,
// the total, and the refund at the price per kWh the user entered. It says plainly what
// the energy is: never a certified meter's reading. When the place's meter was read near
// the period's bounds, the refund is on the energy it counted, with its gap to the
// charges'.
const props = defineProps<{
  vehicle: string
  place: string
  period: StatementPeriod
  price?: number
}>()
const { t } = useI18n()
const f = useFormat()
const periodLabel = usePeriodLabel()
const { statement, isPending, error } = useChargeStatement(
  () => props.vehicle,
  () => props.place,
  () => props.period,
)
// ready: the statement is there to print, neither loading nor failed.
const ready = defineModel<boolean>('ready', { default: false })
watchEffect(() => {
  ready.value = !!statement.value && !isPending.value && !error.value
})
const { settings } = useSettings()
const { vehicle } = useVehicle(() => props.vehicle)

// The vehicle's name and its VIN, once: a vehicle without a name is its VIN.
const vehicleName = computed(() => {
  const v = vehicle.value
  if (!v) return ''
  const label = vehicleLabel(v)
  return label === v.vin ? v.vin : `${label} · ${v.vin}`
})
const days = computed(() => {
  const d = statementDays(props.period)
  return f.calendarRange(d.from, d.to)
})
// The day the account's history starts, when it starts within the period: the API counts
// nothing before it, and the paper says so.
const since = computed(() => {
  const from = statement.value?.from
  if (!from || Date.parse(from) <= Date.parse(statementBounds(props.period).from)) return null
  return f.calendarDay(dayKey(from))
})
const charges = computed(() => statement.value?.charges ?? [])
const currency = computed(() => settings.value?.currency ?? null)
const meter = computed(() => statement.value?.meter ?? null)
// The energy refunded: the meter's when it counted one, else the charges'.
const refunded = computed(() => meter.value?.energy_kwh ?? statement.value?.energy_kwh ?? null)
const amount = computed(() => {
  const e = refunded.value
  const c = currency.value
  if (e === null || !c || props.price === undefined) return null
  return f.amount(amountMinor(e, props.price, c.minor_digits), c)
})
const reading = (r: { read_at: string; index_kwh: number }) => ({
  index: f.quantity(r.index_kwh, 'kWh', 3),
  date: `${f.calendarDay(dayKey(r.read_at))} ${f.time(r.read_at, dayKey(r.read_at))}`,
})
const gap = computed(() => {
  const g = meter.value?.gap_kwh
  if (g === null || g === undefined) return null
  return (g > 0 ? '+' : '') + kwh(g)
})
const estimated = computed(() => charges.value.some((c) => c.energy_source === 'estimate'))

const kwh = (v: number | null) => f.quantity(v, 'kWh', 2)
const basis = (c: StatementCharge) => {
  switch (c.energy_source) {
    case 'charger':
      return t('statement.source.charger')
    case 'maker':
      return t('statement.source.maker')
    case 'estimate':
      return c.efficiency === null
        ? t('statement.source.estimate')
        : t('statement.source.estimateAt', {
            efficiency: f.quantity(c.efficiency * 100, 'percent', 0),
          })
    default:
      return f.unknown()
  }
}
const issued = f.calendarDay(dayKey(new Date().toISOString()))
</script>

<template>
  <v-progress-linear v-if="isPending" indeterminate :aria-label="t('charges.loading')" />
  <v-alert v-else-if="error" type="error" variant="tonal">{{ t('statement.error') }}</v-alert>
  <article v-else-if="statement" class="charge-statement">
    <header class="mb-4">
      <h1 class="text-headline-small">{{ t('statement.title') }}</h1>
      <p class="text-body-large">{{ statement.place.name }}</p>
      <p class="period text-body-medium">{{ periodLabel(period) }} ({{ days }})</p>
      <p v-if="since" class="since text-body-medium">{{ t('statement.since', { date: since }) }}</p>
      <p v-if="vehicle" class="vehicle text-body-medium text-medium-emphasis">
        {{ vehicleName }}
      </p>
    </header>
    <p v-if="!charges.length" class="empty text-body-large text-medium-emphasis">
      {{ t('charges.emptyPlace') }}
    </p>
    <div v-else class="table-wrap">
      <v-table density="compact" class="statement-table">
        <thead>
          <tr>
            <th scope="col">{{ t('report.date') }}</th>
            <th scope="col">{{ t('statement.start') }}</th>
            <th scope="col">{{ t('statement.end') }}</th>
            <th scope="col" class="text-end">{{ t('statement.energy') }}</th>
            <th scope="col">{{ t('statement.basis') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="c in charges" :key="c.id">
            <td>{{ f.calendarDay(dayKey(datedAt(c))) }}</td>
            <td>{{ f.bounds(c.start, dayKey(datedAt(c))) }}</td>
            <td>{{ f.bounds(c.end, dayKey(datedAt(c))) }}</td>
            <td class="text-end">{{ kwh(c.energy_kwh) }}</td>
            <td>{{ basis(c) }}</td>
          </tr>
        </tbody>
        <tfoot>
          <tr class="totals">
            <th scope="row" colspan="3">{{ t('statement.charges', charges.length) }}</th>
            <td class="total text-end">{{ kwh(statement.energy_kwh) }}</td>
            <td />
          </tr>
        </tfoot>
      </v-table>
    </div>
    <p v-if="meter" class="meter-span text-body-medium mt-4">
      {{
        t('statement.meterSpan', {
          startIndex: reading(meter.start).index,
          startDate: reading(meter.start).date,
          endIndex: reading(meter.end).index,
          endDate: reading(meter.end).date,
        })
      }}
    </p>
    <dl v-if="charges.length || meter" class="refund mt-4">
      <template v-if="meter">
        <div class="d-flex ga-2">
          <dt>{{ t('statement.meterEnergy') }}</dt>
          <dd class="meter-energy">
            {{ meter.energy_kwh === null ? f.unknown() : kwh(meter.energy_kwh) }}
          </dd>
        </div>
        <div class="d-flex ga-2">
          <dt>{{ t('statement.chargesEnergy') }}</dt>
          <dd class="charges-energy">{{ kwh(statement.energy_kwh) }}</dd>
        </div>
        <div v-if="gap" class="d-flex ga-2">
          <dt>{{ t('statement.gap') }}</dt>
          <dd class="gap">{{ gap }}</dd>
        </div>
      </template>
      <div class="d-flex ga-2">
        <dt>{{ t('statement.price') }}</dt>
        <dd class="price">
          {{ price === undefined ? t('statement.noPrice') : f.price(price, currency) }}
        </dd>
      </div>
      <div class="d-flex ga-2">
        <dt>{{ t('statement.amount') }}</dt>
        <dd class="amount font-weight-bold">
          <template v-if="amount">{{ amount }}</template>
          <router-link v-else-if="!currency" :to="{ name: 'settings' }" class="text-primary">
            {{ t('statement.noCurrency') }}
          </router-link>
          <template v-else>{{ f.unknown() }}</template>
        </dd>
      </div>
    </dl>
    <p v-if="meter && meter.energy_kwh !== null" class="note meter text-body-small mt-3">
      {{ t('statement.meterNote') }}
    </p>
    <p v-else-if="meter" class="note meter-backwards text-body-small mt-3">
      {{ t('statement.meterBackwards') }}
    </p>
    <p class="note text-body-small text-medium-emphasis mt-3">{{ t('statement.note') }}</p>
    <p v-if="estimated" class="note estimate text-body-small text-medium-emphasis">
      {{ t('statement.estimateNote') }}
    </p>
    <p v-if="statement.energy_unknown" class="note unknown text-body-small text-medium-emphasis">
      {{ t('statement.unknown', statement.energy_unknown) }}
    </p>
    <p class="issued text-body-small text-medium-emphasis mt-3">
      {{ t('statement.issued', { date: issued }) }}
    </p>
  </article>
</template>

<style scoped>
.table-wrap {
  overflow-x: auto;
}
.statement-table td,
.statement-table th {
  white-space: nowrap;
}
.totals th,
.totals td {
  font-weight: 600;
}
.refund dt::after {
  content: ':';
}
.refund dd {
  margin: 0;
}
</style>
