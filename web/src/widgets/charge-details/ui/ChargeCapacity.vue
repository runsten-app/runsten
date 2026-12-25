<script setup lang="ts">
import { mdiInformationOutline } from '@mdi/js'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Battery, EstimateSource } from '@/entities/battery'
import { useBattery } from '@/features/view-battery'
import { useFormat } from '@/shared/lib'
import { TileFigure } from '@/shared/ui'

const props = defineProps<{ vehicle: string; id: string }>()
const { t } = useI18n()
const f = useFormat()
const { battery, error, isPending } = useBattery(() => props.vehicle)

type Exclusion = Battery['exclusions'][number]

function sourceLabel(source: EstimateSource) {
  return {
    power: t('battery.chart.capacity.power'),
    billed: t('battery.chart.capacity.billed'),
    rated: t('battery.chart.capacity.rated'),
  }[source]
}

function explain(x: Exclusion) {
  const reason = {
    reconstructed: t('battery.why.reconstructed'),
    no_power: t('battery.session.noPower'),
    high_soc:
      x.source === 'power'
        ? t('battery.session.noSpan', { limit: f.quantity(x.maximum, 'percent') })
        : t('battery.why.highSoc'),
    span_soc: t('battery.why.spanSoc'),
    power_gap: t('battery.session.gap'),
    low_power: t('battery.why.lowPower'),
    implausible: t('battery.why.implausible'),
    no_efficiency: t('battery.why.noEfficiency'),
    low_soc: t('battery.why.lowSoc'),
  }[x.reason]
  if (x.value === null) return reason
  function format(v: number) {
    switch (x.reason) {
      case 'power_gap':
        return v % 60 === 0
          ? t('battery.session.minutes', { n: f.number(v / 60) })
          : t('battery.session.seconds', { n: f.number(v, 6) })
      case 'low_power':
        return f.quantity(v, 'kW', 3)
      case 'implausible':
        return f.quantity(v, 'kWh', 3)
      default:
        return f.quantity(v, 'percent', 2)
    }
  }
  const values = [format(x.value)]
  if (x.minimum !== null) values.push(t('battery.session.minimum', { limit: format(x.minimum) }))
  if (x.maximum !== null) values.push(t('battery.session.maximum', { limit: format(x.maximum) }))
  return reason + ' (' + values.join(', ') + ')'
}

// Older servers return the trend without per-charge outcomes.
const supported = computed(() => Array.isArray(battery.value?.exclusions))

// A short charge alone cannot tell the capacity. Keep independent estimates
// and other exclusions when more than one source reported this charge.
const outcomes = computed(() => {
  const b = battery.value
  if (!b || !supported.value) return []
  return [
    ...b.estimates
      .filter((e) => e.charge === props.id)
      .map((e) => ({
        source: e.source,
        reason: null,
        value: f.quantity(e.capacity_kwh, 'kWh'),
        text: e.in_current ? t('battery.session.current') : t('battery.session.kept'),
      })),
    ...b.exclusions
      .filter((x) => x.charge === props.id)
      .map((x) => ({
        source: x.source,
        reason: x.reason,
        value: null,
        text: t('battery.session.excluded', { reason: explain(x) }),
      })),
  ]
})
const rows = computed(() => outcomes.value.filter((row) => row.reason !== 'span_soc'))
const singleValue = computed(() => {
  const estimates = rows.value.filter((row) => row.value !== null)
  return estimates.length === 1 ? estimates[0]?.value : null
})
</script>
<template>
  <section v-if="!outcomes.length || rows.length" class="charge-capacity mt-4">
    <h3 class="text-title-small mb-1">
      <span>{{ t('battery.tile.capacity') }}</span>
      <TileFigure v-if="singleValue" size="small" :text="singleValue" />
    </h3>
    <p v-if="isPending">{{ t('battery.loading') }}</p>
    <p v-else-if="error || !supported">{{ t('battery.error') }}</p>
    <p v-else-if="!outcomes.length">{{ t('battery.session.none') }}</p>
    <dl v-else>
      <div v-for="row in rows" :key="row.source" class="fact">
        <dt class="text-body-small text-medium-emphasis">{{ sourceLabel(row.source) }}</dt>
        <dd class="ma-0 text-body-medium">
          <template v-if="row.value">
            <TileFigure v-if="!singleValue" size="small" :text="row.value" />
            <p class="text-body-small text-medium-emphasis">{{ row.text }}</p>
          </template>
          <v-tooltip
            v-else-if="row.source === 'power' && row.reason"
            :text="row.text"
            :aria-label="row.text"
            open-on-click
            max-width="280"
          >
            <template #activator="{ props: activator }">
              <button type="button" class="capacity-hint text-medium-emphasis" v-bind="activator">
                {{ t('battery.session.notUsed') }}
                <v-icon :icon="mdiInformationOutline" size="small" aria-hidden="true" />
              </button>
            </template>
          </v-tooltip>
          <template v-else>{{ row.text }}</template>
        </dd>
      </div>
    </dl>
  </section>
</template>
<style scoped>
h3 {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 0.5rem;
}
dl {
  display: grid;
  gap: 0.5rem;
}
.capacity-hint {
  padding: 0;
  border: 0;
  background: transparent;
  font: inherit;
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  min-height: 44px;
  cursor: help;
}
</style>
