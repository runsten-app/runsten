<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { usePurposeLabel } from '@/entities/trip'
import { useChargerEnergy, useStats } from '@/features/view-stats'
import { useFormat, type Spoken } from '@/shared/lib'
import { SpokenText } from '@/shared/ui'

// PeriodTotals sums the trips or the charges of the list's period, in one line. An event
// counts where it started: one across a limit of the period is listed, not counted, and
// the line says so ("started in the period"). The cost of the charges comes with the
// account's currency only: without it, none is known. With a place, the charges of the
// place only, as the list.
const props = defineProps<{
  vehicle: string
  from?: string
  to?: string
  kind: 'trips' | 'charges'
  place?: string
  chargeType?: 'AC' | 'DC'
}>()
const { t } = useI18n()
const f = useFormat()
const chargerEnergy = useChargerEnergy()
const { stats, error } = useStats(
  () => props.vehicle,
  () => props.from,
  () => props.to,
  undefined,
  () => props.place,
  true,
  () => props.chargeType,
)
const filtered = computed(() => !!(props.from || props.to))

type Totals = NonNullable<typeof stats.value>['totals']
const said = (text: string): Spoken => ({ text, spoken: text })

function tripParts(s: Totals['trips']): string[] {
  const parts = [
    filtered.value ? t('stats.trips.inPeriod', s.count) : t('stats.trips.all', s.count),
  ]
  if (s.reconstructed) parts.push(t('stats.trips.reconstructed', s.reconstructed))
  parts.push(f.distance(s.distance_km))
  if (s.distance_unknown) parts.push(t('stats.trips.distanceUnknown', s.distance_unknown))
  const c = s.consumption_kwh_per_100km
  parts.push(
    c === null
      ? t('stats.trips.consumptionUnknown')
      : t('stats.trips.consumption', { value: f.quantity(c, 'kWhPer100km') }),
  )
  return parts
}

function chargeParts(s: Totals['charges']): string[] {
  const parts = [
    filtered.value ? t('stats.charges.inPeriod', s.count) : t('stats.charges.all', s.count),
  ]
  if (s.measured || s.estimated)
    parts.push(t('stats.charges.energy', { value: chargerEnergy.value(s) }))
  return parts
}

// costParts sum the known costs ("€42.10 – €45.60").
function costParts(s: Totals['charges']): Spoken[] {
  const currency = stats.value?.currency
  if (!currency) return []
  return s.cost_unknown < s.count ? [f.amounts(s.cost, currency)] : []
}

const details = computed(() => {
  const s = stats.value?.totals.charges
  if (props.kind !== 'charges' || !s?.count) return []
  const notes = chargerEnergy.coverage(s)
  if (stats.value?.currency) {
    if (s.cost_unknown) notes.push(t('stats.charges.costUnknown', s.cost_unknown))
    if (s.cost_entered) notes.push(t('stats.charges.costEntered', s.cost_entered))
  }
  if (s.reconstructed) notes.push(t('stats.charges.reconstructed', s.reconstructed))
  const { ac, dc, unknown } = s.by_type
  if (ac.count && dc.count) notes.push(t('stats.charges.types', { ac: ac.count, dc: dc.count }))
  if (unknown.count) notes.push(t('stats.charges.typeUnknown', unknown.count))
  return notes
})

// The trips by purpose, once one has a purpose: how far, and what they cost.
const purposeLabel = usePurposeLabel()
const purposeOrder = ['business', 'commute', 'personal', 'none'] as const
const byPurpose = computed(() => {
  const b = stats.value?.trips_by_purpose
  if (props.kind !== 'trips' || !b || b.none.count === stats.value?.totals.trips.count) return []
  const currency = stats.value?.currency ?? null
  return purposeOrder
    .filter((p) => b[p].count)
    .map((p) => {
      const s = b[p]
      const name = purposeLabel(p)
      const parts = [name, f.distance(s.distance_km)]
      const spokenParts = [...parts]
      if (currency && s.cost_unknown < s.count) {
        const a = f.amounts(s.cost, currency)
        parts.push(a.text)
        spokenParts.push(a.spoken)
      }
      return { purpose: p, km: s.distance_km, text: parts.join(' '), spoken: spokenParts.join(' ') }
    })
})
const totalKm = computed(() => byPurpose.value.reduce((sum, p) => sum + p.km, 0))

// Nothing without an event: the list says it is empty.
const parts = computed<Spoken[]>(() => {
  const s = stats.value?.totals
  if (!s) return []
  if (props.kind === 'trips') return s.trips.count ? tripParts(s.trips).map(said) : []
  if (!s.charges.count) return []
  return [...chargeParts(s.charges).map(said), ...costParts(s.charges)]
})
</script>

<template>
  <p v-if="parts.length" class="period-totals text-body-medium mb-3">
    <template v-for="(p, i) in parts" :key="i"
      ><template v-if="i"> · </template><SpokenText :text="p.text" :spoken="p.spoken"
    /></template>
    <span v-if="details.length" class="d-block text-body-small text-medium-emphasis mt-1">{{
      ' ' + details.join(' · ')
    }}</span>
  </p>
  <p v-else-if="error" class="period-totals text-body-medium text-medium-emphasis mb-3">
    {{ t('stats.error') }}
  </p>
  <div v-if="byPurpose.length" class="by-purpose mb-3">
    <div v-if="totalKm" class="split mb-1" aria-hidden="true">
      <span
        v-for="p in byPurpose"
        :key="p.purpose"
        :class="['segment', p.purpose]"
        :style="{ inlineSize: `${(p.km / totalKm) * 100}%` }"
      />
    </div>
    <p class="text-body-small text-medium-emphasis">
      <template v-for="(p, i) in byPurpose" :key="p.purpose"
        ><template v-if="i"> · </template
        ><span :class="['dot', p.purpose]" aria-hidden="true" /><SpokenText
          :text="p.text"
          :spoken="p.spoken"
      /></template>
    </p>
  </div>
</template>

<style scoped>
.split {
  display: flex;
  block-size: 6px;
  max-inline-size: 32rem;
  border-radius: 3px;
  overflow: hidden;
  background: rgb(var(--v-theme-track));
}
.segment,
.dot {
  background: rgb(var(--v-theme-on-surface));
  opacity: 0.25;
}
.dot {
  display: inline-block;
  inline-size: 0.6em;
  block-size: 0.6em;
  border-radius: 2px;
  margin-inline-end: 0.3em;
}
.business {
  background: rgb(var(--v-theme-secondary));
  opacity: 1;
}
.commute {
  background: rgb(var(--v-theme-chart-5));
  opacity: 1;
}
.personal {
  background: rgb(var(--v-theme-chart-3));
  opacity: 1;
}
</style>
