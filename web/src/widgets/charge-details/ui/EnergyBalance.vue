<script setup lang="ts">
import { mdiTransmissionTower, mdiWhiteBalanceSunny, mdiHelpCircleOutline } from '@mdi/js'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Charge } from '@/entities/charge'
import { useFormat } from '@/shared/lib'

const props = defineProps<{ charge: Charge; delivered: number | null }>()
const { t } = useI18n()
const f = useFormat()
const battery = computed(() => props.charge.energy?.battery)
const supply = computed(() => props.charge.energy?.supply)
const losses = computed(() => props.charge.energy?.losses)
const level = computed(() => {
  const { start_soc_pct: start, end_soc_pct: end } = props.charge
  return start != null && end != null && start >= 0 && end <= 100 && end > start
    ? { start, end }
    : null
})
const gridOnly = computed(() => {
  const data = supply.value
  return (
    data?.coverage === 'complete' &&
    data.totals.grid_kwh > 0 &&
    data.totals.solar_kwh === 0 &&
    data.totals.unknown_kwh === 0
  )
})
const sources = computed(() => {
  const totals = supply.value?.totals
  if (!totals) return []
  const total = totals.solar_kwh + totals.grid_kwh + totals.unknown_kwh
  let offset = 0
  return [
    { icon: mdiWhiteBalanceSunny, label: t('supply.solar'), kwh: totals.solar_kwh, color: 'solar' },
    { icon: mdiTransmissionTower, label: t('supply.grid'), kwh: totals.grid_kwh, color: 'grid' },
    {
      icon: mdiHelpCircleOutline,
      label: t('supply.unknown'),
      kwh: totals.unknown_kwh,
      color: 'unknown',
    },
  ]
    .filter((part) => part.kwh > 0)
    .map((part) => {
      const share = (100 * part.kwh) / total
      const segment = { ...part, share, offset }
      offset += share
      return segment
    })
})
// The server compares the two readings only when their time windows align.
const uses = computed(() =>
  battery.value && losses.value
    ? [
        {
          label: t('energyBalance.battery'),
          kwh: battery.value.kwh,
          share: 100 - losses.value.pct,
          color: 'battery',
        },
        {
          label: t('energyBalance.losses'),
          kwh: losses.value.kwh,
          share: losses.value.pct,
          color: 'unknown',
        },
      ]
    : [],
)
</script>
<template>
  <div class="balance">
    <div v-if="level" class="soc-gain mb-4">
      <div class="total">
        <span>{{ t('charge.soc') }}</span>
        <strong class="text-title-large">{{ f.change(level.start, level.end, 'percent') }}</strong>
      </div>
      <div aria-hidden="true" class="gauge">
        <span :style="{ width: level.start + '%' }" />
        <span :style="{ width: level.end - level.start + '%' }" />
      </div>
      <div v-if="charge.capacity_kwh != null" class="text-body-small text-medium-emphasis">
        {{ t('battery.tile.reference') }} · {{ f.quantity(charge.capacity_kwh, 'kWh') }}
      </div>
    </div>
    <div v-if="delivered !== null" class="total">
      <span>{{ t('energyBalance.delivered') }}</span>
      <strong class="text-title-large">{{ f.quantity(delivered, 'kWh', 3) }}</strong>
    </div>
    <div v-if="uses.length" class="split">
      <div class="text-body-medium">
        {{ t('energyBalance.use')
        }}<span v-if="losses?.estimated" class="text-medium-emphasis">
          · {{ t('energyBalance.estimated') }}</span
        >
      </div>
      <div class="track" aria-hidden="true">
        <span
          v-for="part in uses"
          :key="part.color"
          :class="part.color"
          :style="{ flex: part.kwh }"
        />
      </div>
      <div class="legend text-body-medium">
        <div v-for="part in uses" :key="part.color">
          <i :class="part.color" aria-hidden="true" />{{ part.label }}
          <strong class="d-block">{{ f.quantity(part.kwh, 'kWh', 3) }}</strong>
          <span class="text-medium-emphasis">{{ f.quantity(part.share, 'percent', 1) }}</span>
        </div>
      </div>
    </div>
    <div v-if="gridOnly && supply" class="grid-only mt-3">
      <v-icon :icon="mdiTransmissionTower" color="chart-2" size="small" aria-hidden="true" />
      {{ t('supply.grid') }} · {{ f.quantity(100, 'percent') }}
      <span v-if="supply.method === 'estimated'"> · {{ t('supply.estimated') }}</span>
    </div>
    <div v-else-if="sources[0] && supply" class="split">
      <h3 class="text-title-small">{{ t('supply.title') }}</h3>
      <p class="text-body-small text-medium-emphasis">
        {{ supply.method === 'estimated' ? t('supply.estimated') : t('supply.reported') }}
      </p>
      <div class="origin">
        <div class="ring">
          <svg viewBox="0 0 100 100" aria-hidden="true">
            <circle
              v-for="part in sources"
              :key="part.color"
              :class="part.color"
              cx="50"
              cy="50"
              r="43"
              fill="none"
              stroke-width="12"
              pathLength="100"
              :stroke-dasharray="part.share + ' 100'"
              :stroke-dashoffset="-part.offset"
            />
          </svg>
          <div class="text-center">
            <strong>{{ f.quantity(sources[0].share, 'percent', 1) }}</strong>
            <div class="text-body-small">{{ sources[0].label }}</div>
          </div>
        </div>
        <div class="text-body-medium">
          <div v-for="part in sources" :key="part.color" class="my-2">
            <v-icon
              :icon="part.icon"
              :class="part.color"
              class="source-icon me-1"
              size="small"
              aria-hidden="true"
            />{{ part.label }} ·
            {{ f.quantity(part.kwh, 'kWh', 3) }}
          </div>
        </div>
      </div>
    </div>
    <div v-if="battery && !losses" class="total">
      <span
        >{{ t('energyBalance.battery')
        }}<span v-if="battery.estimated"> · {{ t('energyBalance.estimated') }}</span></span
      >
      <strong>{{ f.quantity(battery.kwh, 'kWh', 3) }}</strong>
    </div>
    <p v-if="delivered !== null && !losses" class="text-body-small text-medium-emphasis mt-1">
      {{ t('energyBalance.unavailable') }}
    </p>
    <p v-if="delivered === null && !battery">
      {{ t('charge.energySoc') }} · {{ f.quantity(charge.energy_soc_kwh, 'kWh') }}
    </p>
    <p v-if="charge.energy?.measurement_reason === 'incomplete'" class="mt-2 text-body-medium">
      {{ t('readings.incomplete') }}
    </p>
  </div>
</template>
<style scoped>
.gauge {
  display: flex;
  height: 1rem;
  border-radius: var(--v-control-radius);
  overflow: hidden;
  background: rgb(var(--v-theme-track));
  margin: 0.6rem 0 0.4rem;
}
.gauge span:first-child {
  background: rgb(var(--v-theme-chart-3));
}
.gauge span:last-child {
  background: rgb(var(--v-theme-chart-5));
  box-shadow: inset 2px 0 rgb(var(--v-theme-surface));
}

.balance {
  padding-bottom: 1rem;
}
.total,
.legend {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.35rem 1rem;
}
.legend > div {
  flex: 1;
  min-width: 7rem;
}
.legend > div:last-child {
  text-align: end;
}
.total strong {
  font-variant-numeric: tabular-nums;
}
.split,
.total + .total,
.split + .total {
  margin-top: 1rem;
}
.track {
  display: flex;
  height: 1.15rem;
  border-radius: var(--v-control-radius);
  overflow: hidden;
  margin: 0.45rem 0;
}
.solar {
  --series: rgb(var(--v-theme-chart-1));
}
.grid {
  --series: rgb(var(--v-theme-chart-2));
}
.battery {
  --series: rgb(var(--v-theme-chart-5));
}
.unknown {
  --series: rgb(var(--v-theme-chart-3));
}
.origin {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.5rem 1.25rem;
  margin-top: 0.75rem;
}
.ring {
  width: 8.5rem;
  aspect-ratio: 1;
  position: relative;
  display: grid;
  place-items: center;
  font-variant-numeric: tabular-nums;
}
.ring svg {
  position: absolute;
  inset: 0;
  width: 100%;
  transform: rotate(-90deg);
}
.ring circle {
  stroke: var(--series);
}
.ring div {
  max-width: 6rem;
  overflow-wrap: anywhere;
}
.ring strong {
  font-size: 1.15rem;
}
.source-icon {
  color: var(--series);
}
.track span,
.legend i {
  background: var(--series);
}
.legend i {
  display: inline-block;
  width: 0.6rem;
  height: 0.6rem;
  border-radius: 50%;
  margin-inline-end: 0.4rem;
}
</style>
