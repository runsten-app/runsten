<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Battery, EstimateSource } from '@/entities/battery'
import { useBattery } from '@/features/view-battery'
import { useFormat } from '@/shared/lib'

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

const rows = computed(() => {
  const b = battery.value
  if (!b || !supported.value) return []
  return [
    ...b.estimates
      .filter((e) => e.charge === props.id)
      .map((e) => ({
        source: e.source,
        text: e.in_current
          ? t('battery.session.current', { value: f.quantity(e.capacity_kwh, 'kWh') })
          : t('battery.session.kept', { value: f.quantity(e.capacity_kwh, 'kWh') }),
      })),
    ...b.exclusions
      .filter((x) => x.charge === props.id)
      .map((x) => ({
        source: x.source,
        text: t('battery.session.excluded', { reason: explain(x) }),
      })),
  ]
})
</script>
<template>
  <section class="charge-capacity mt-4">
    <h3 class="text-title-small mb-1">{{ t('battery.tile.capacity') }}</h3>
    <p v-if="isPending">{{ t('battery.loading') }}</p>
    <p v-else-if="error || !supported">{{ t('battery.error') }}</p>
    <p v-else-if="!rows.length">{{ t('battery.session.none') }}</p>
    <dl v-else>
      <template v-for="row in rows" :key="row.source">
        <dt class="text-body-medium font-weight-medium">{{ sourceLabel(row.source) }}</dt>
        <dd class="text-body-medium mb-1">{{ row.text }}</dd>
      </template>
    </dl>
  </section>
</template>
