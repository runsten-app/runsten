<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Stats } from '@/entities/stats'
import { useChargerEnergy } from '@/features/view-stats'
import { useFormat } from '@/shared/lib'

const props = defineProps<{
  stats: Stats
  labels: string[]
  intervalHeader: string
  noCosts: boolean
}>()
const start = defineModel<string>({ required: true })
const { t } = useI18n()
const f = useFormat()
const chargerEnergy = useChargerEnergy()
const charges = computed(
  () =>
    props.stats.buckets.find((b) => b.start === start.value)?.charges ?? props.stats.totals.charges,
)
const measured = computed(() => charges.value.charger)
const cost = computed(() => {
  const c = charges.value
  if (props.noCosts || !props.stats.currency || c.cost_unknown >= c.count) return null
  return f.amounts(c.cost, props.stats.currency)
})
// Only the sessions whose battery and charger windows match contribute to both sides.
const balance = computed(() => {
  const c = measured.value
  if (!c?.comparable || c.comparable_kwh <= 0) return null
  return { gain: c.comparable_kwh - c.losses_kwh, pct: (100 * c.losses_kwh) / c.comparable_kwh }
})
</script>
<template>
  <div class="charge-period">
    <div class="selection">
      <select v-model="start" :aria-label="intervalHeader">
        <option value="">{{ t('supply.period') }}</option>
        <option v-for="(b, i) in stats.buckets" :key="b.start" :value="b.start">
          {{ labels[i] }}
        </option>
      </select>
      <span>{{ t('stats.charges.all', charges.count) }}</span>
    </div>
    <div aria-live="polite">
      <div v-if="charges.count" class="figures">
        <div>
          <span>{{ t('stats.chart.energy.title') }}</span>
          <strong>{{ chargerEnergy.value(charges) }}</strong>
          <small>{{ chargerEnergy.coverage(charges).join(' · ') }}</small>
        </div>
        <div v-if="cost">
          <span>{{ t('charge.cost.title') }}</span>
          <strong :aria-label="cost.spoken">{{ cost.text }}</strong>
          <small v-if="charges.cost_unknown">{{
            t('stats.charges.costUnknown', charges.cost_unknown)
          }}</small>
        </div>
      </div>
      <div v-if="measured && balance" class="mt-4">
        <p>
          {{ t('energyBalance.comparable') }} ·
          {{ t('supply.sessions', { n: measured.comparable, total: charges.count }) }} ·
          {{ f.quantity(measured.comparable_kwh, 'kWh', 3) }}
        </p>
        <div class="track" aria-hidden="true"><div :style="{ width: balance.pct + '%' }" /></div>
        <div class="selection">
          <span>{{ t('energyBalance.battery') }} · {{ f.quantity(balance.gain, 'kWh') }}</span>
          <span
            >{{ measured.estimated ? t('charge.estimatedLosses') : t('energyBalance.losses') }} ·
            {{ f.quantity(measured.losses_kwh, 'kWh') }} ·
            {{ f.quantity(balance.pct, 'percent', 1) }}</span
          >
        </div>
      </div>
    </div>
  </div>
</template>
<style scoped>
.charge-period {
  font-variant-numeric: tabular-nums;
}
.selection,
.figures {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: baseline;
  gap: 0.5rem 1rem;
}
.selection select {
  appearance: auto;
  color: rgb(var(--v-theme-on-surface));
  background: rgb(var(--v-theme-surface-variant));
  padding: 0.5rem;
  border-radius: var(--v-control-radius);
  min-height: 44px;
  max-width: 100%;
  cursor: pointer;
}
.figures {
  margin-top: 0.75rem;
  align-items: flex-start;
}
.figures > div {
  flex: 1 1 8rem;
}
.figures span,
small {
  color: rgb(var(--v-theme-text-secondary));
  font-size: 0.875rem;
}
strong {
  display: block;
  font: 400 1.25rem var(--v-font-display);
  margin-top: 0.2rem;
}
.track {
  display: flex;
  justify-content: flex-end;
  height: 0.95rem;
  background: rgb(var(--v-theme-chart-5));
  margin: 0.5rem 0;
  border-radius: var(--v-control-radius);
  overflow: hidden;
}
.track div {
  background: rgb(var(--v-theme-chart-3));
}
</style>
