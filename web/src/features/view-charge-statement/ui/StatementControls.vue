<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useFormat } from '@/shared/lib'
import { usePeriodLabel } from '../composables/usePeriodLabel'
import { useStatementPlaces } from '../composables/useStatementPlaces'
import { useStatementQuery } from '../composables/useStatementQuery'
import {
  periodOf,
  recentPeriods,
  statementDays,
  statementPeriodKey,
  type StatementKind,
} from '../model/statementPeriod'

// StatementControls chooses what a statement shows: one of the account's places, a month
// or a quarter, and the price per kWh the refund takes. Only the URL's query changes.
const props = defineProps<{ currency: string | null }>()
const { t, locale } = useI18n()
const f = useFormat()
const label = usePeriodLabel()
const { places } = useStatementPlaces()
const { place, period, priceText, price, setPlace, setPeriod, setPrice } = useStatementQuery()

const placeItems = computed(() =>
  [...(places.value ?? [])]
    .sort((a, b) => a.name.localeCompare(b.name, locale.value))
    .map((p) => ({ title: p.name, value: p.id })),
)
const kinds: StatementKind[] = ['month', 'quarter']
const kindLabels = computed<Record<StatementKind, string>>(() => ({
  month: t('statement.month'),
  quarter: t('statement.quarter'),
}))
// Another kind keeps the period's first day: November gives the fourth quarter, the
// fourth quarter October.
function setKind(k: StatementKind) {
  if (k === period.value.kind) return
  const first = statementDays(period.value).from
  const [y, m] = first.split('-').map(Number)
  void setPeriod(periodOf(k, new Date(y ?? 0, (m ?? 1) - 1, 1)))
}
const periodItems = computed(() =>
  recentPeriods(period.value.kind, new Date(), period.value).map((p) => ({
    title: label(p),
    value: statementPeriodKey(p),
    period: p,
  })),
)
function choosePeriod(key: string) {
  const p = periodItems.value.find((i) => i.value === key)?.period
  if (p) void setPeriod(p)
}
const priceError = computed(() =>
  priceText.value && price.value === undefined ? t('statement.priceInvalid') : undefined,
)
const priceSuffix = computed(() =>
  props.currency ? `${f.currencySymbol(props.currency)}/kWh` : '/kWh',
)
</script>

<template>
  <div class="statement-controls d-flex flex-wrap align-start ga-3">
    <v-select
      :model-value="place ?? null"
      :items="placeItems"
      :label="t('statement.place')"
      :no-data-text="t('statement.noPlace')"
      class="statement-place"
      variant="solo"
      bg-color="surface"
      density="compact"
      flat
      hide-details
      @update:model-value="(p: string) => setPlace(p)"
    />
    <v-btn-toggle
      :model-value="period.kind"
      mandatory
      density="compact"
      class="segmented statement-kind"
      role="group"
      :aria-label="t('statement.kind')"
      @update:model-value="setKind"
    >
      <v-btn v-for="k in kinds" :key="k" :value="k" :aria-pressed="k === period.kind">
        {{ kindLabels[k] }}
      </v-btn>
    </v-btn-toggle>
    <v-select
      :model-value="statementPeriodKey(period)"
      :items="periodItems"
      :label="t('statement.period')"
      class="statement-period"
      variant="solo"
      bg-color="surface"
      density="compact"
      flat
      hide-details
      @update:model-value="choosePeriod"
    />
    <v-text-field
      :model-value="priceText"
      :label="t('statement.price')"
      :suffix="priceSuffix"
      :error-messages="priceError"
      :aria-invalid="priceError ? 'true' : undefined"
      :hint="t('statement.priceHint')"
      inputmode="decimal"
      class="statement-price"
      variant="solo"
      bg-color="surface"
      density="compact"
      flat
      @update:model-value="setPrice"
    />
  </div>
</template>

<style scoped>
.statement-place,
.statement-period {
  min-inline-size: 12rem;
  max-inline-size: 20rem;
}
.statement-price {
  min-inline-size: 12rem;
  max-inline-size: 16rem;
}
/* As tall as the fields beside it. */
.statement-kind {
  block-size: 40px;
}
.statement-kind :deep(.v-btn) {
  block-size: 100%;
}
</style>
