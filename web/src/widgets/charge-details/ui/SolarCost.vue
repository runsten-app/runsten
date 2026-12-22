<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Charge } from '@/entities/charge'
import { useFormat, type CurrencyUnit } from '@/shared/lib'

const props = defineProps<{
  totals: NonNullable<Charge['energy']['supply']>['totals']
  spend: number
  currency: CurrencyUnit
  stored?: number
}>()
const f = useFormat()
const { t } = useI18n()
const amount = (minor: number) => f.amount(minor, props.currency)
function average(minor: number, kwh: number) {
  const scale = 10 ** props.currency.minor_digits
  return f.price(Math.round((minor * 10) / kwh) / (scale * 10), props.currency)
}
// Preserve the server's interval pricing and minor-unit rounding. The displayed
// averages explain the totals and never participate in the comparison.
const comparison = computed(() => {
  const { forgone_minor: forgone, savings_minor: savings } = props.totals
  if (forgone == null || savings == null) return null
  const net = props.spend + forgone
  const baseline = net + savings
  return { forgone, savings, net, baseline, scale: Math.max(net, baseline) }
})
const delivered = computed(() => props.totals.grid_kwh + props.totals.solar_kwh)
</script>
<template>
  <section class="solar-cost mt-4">
    <div class="line">
      {{ t('solarCost.purchased') }}
      <strong class="text-title-large">{{ amount(spend) }}</strong>
    </div>
    <div v-if="totals.forgone_minor != null" class="line mt-2">
      {{ t('solarCost.forgone') }}
      <strong>{{ amount(totals.forgone_minor) }}</strong>
    </div>
    <div v-if="comparison" class="line mt-2" :class="comparison.savings > 0 ? 'text-success' : ''">
      {{ comparison.savings < 0 ? t('solarCost.extra') : t('solarCost.saved') }}
      <strong
        >{{ amount(Math.abs(comparison.savings)) }}
        <span v-if="comparison.baseline > 0">
          ·
          {{
            f.quantity((Math.abs(comparison.savings) * 100) / comparison.baseline, 'percent', 1)
          }}</span
        >
      </strong>
    </div>
    <p v-else class="mt-2 text-body-medium">{{ t('solarCost.missing') }}</p>
    <details class="mt-4">
      <summary class="text-primary">{{ t('solarCost.show') }}</summary>
      <div
        v-if="
          comparison &&
          comparison.scale > 0 &&
          comparison.baseline >= 0 &&
          spend >= 0 &&
          comparison.forgone >= 0
        "
        class="comparison text-body-medium mt-4"
      >
        <div class="line">
          <span>{{ t('solarCost.baseline') }}</span><span>{{ amount(comparison.baseline) }}</span>
        </div>
        <div class="bar" aria-hidden="true">
          <i :style="{ width: (100 * comparison.baseline) / comparison.scale + '%' }" />
        </div>
        <div class="line">
          <span>{{ t('solarCost.net') }}</span><span>{{ amount(comparison.net) }}</span>
        </div>
        <div class="bar" aria-hidden="true">
          <i :style="{ width: (100 * spend) / comparison.scale + '%' }" />
          <i
            class="solar"
            :style="{ width: (100 * comparison.forgone) / comparison.scale + '%' }"
          />
        </div>
        <div class="line text-body-small text-medium-emphasis">
          <span><i aria-hidden="true" />{{ t('supply.spend') }}</span>
          <span><i class="solar" aria-hidden="true" />{{ t('supply.forgone') }}</span>
        </div>
      </div>
      <dl class="text-body-medium mt-4">
        <div>
          <dt>{{ t('supply.spend') }}</dt>
          <dd>{{ amount(spend) }}</dd>
          <dd v-if="totals.grid_kwh > 0" class="formula">
            {{ f.quantity(totals.grid_kwh, 'kWh', 3) + ' × ' + average(spend, totals.grid_kwh) }}
          </dd>
        </div>
        <template v-if="comparison">
          <div>
            <dt>{{ t('supply.forgone') }}</dt>
            <dd>{{ amount(comparison.forgone) }}</dd>
            <dd class="formula">
              {{
                f.quantity(totals.solar_kwh, 'kWh', 3) +
                ' × ' +
                average(comparison.forgone, totals.solar_kwh)
              }}
            </dd>
          </div>
          <div class="subtotal">
            <dt>{{ t('solarCost.net') }}</dt>
            <dd>{{ amount(comparison.net) }}</dd>
            <dd class="formula">{{ amount(spend) + ' + ' + amount(comparison.forgone) }}</dd>
          </div>
          <div>
            <dt>{{ t('solarCost.baseline') }}</dt>
            <dd>{{ amount(comparison.baseline) }}</dd>
            <dd class="formula">
              {{
                f.quantity(delivered, 'kWh', 3) + ' × ' + average(comparison.baseline, delivered)
              }}
            </dd>
          </div>
          <div>
            <dt>{{ t('supply.savings') }}</dt>
            <dd>{{ amount(comparison.savings) }}</dd>
            <dd class="formula">
              {{ amount(comparison.baseline) + ' − ' + amount(comparison.net) }}
            </dd>
          </div>
          <div v-if="stored && stored > 0">
            <dt>{{ t('solarCost.stored') }}</dt>
            <dd>{{ average(comparison.net, stored) }}</dd>
            <dd class="formula">
              {{ amount(comparison.net) + ' ÷ ' + f.quantity(stored, 'kWh', 3) }}
            </dd>
          </div>
        </template>
      </dl>
      <p class="text-body-small text-medium-emphasis mt-3">
        {{ t('solarCost.average') }}.
        <template v-if="comparison">{{ t('solarCost.help') }}</template>
      </p>
    </details>
  </section>
</template>
<style scoped>
.solar-cost > .line {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
}
.solar-cost > .line strong {
  text-align: end;
}

.bar {
  display: flex;
  height: 0.85rem;
  margin: 0.35rem 0 0.85rem;
  border-radius: var(--v-control-radius);
  overflow: hidden;
}
i {
  background: rgb(var(--v-theme-chart-2));
}
i.solar {
  background: rgb(var(--v-theme-chart-1));
}
.line i {
  display: inline-block;
  width: 0.6rem;
  height: 0.6rem;
  border-radius: 50%;
  margin-inline-end: 0.4rem;
}

.line,
dl > div {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 0.2rem 0.75rem;
  flex-wrap: wrap;
}
strong,
dd {
  font-variant-numeric: tabular-nums;
}
details,
.subtotal {
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.14);
}
summary {
  cursor: pointer;
  padding: 0.85rem 0;
}
dl {
  display: grid;
  gap: 0.8rem;
}
dt {
  flex: 1;
  min-width: 8rem;
}
dd {
  margin: 0;
  font-weight: 600;
}
.formula {
  flex-basis: 100%;
  color: rgb(var(--v-theme-text-secondary));
  font-weight: 400;
}
.subtotal {
  padding-top: 0.8rem;
  font-weight: 600;
}
</style>
