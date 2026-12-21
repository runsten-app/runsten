<script setup lang="ts">
import { mdiArrowLeft, mdiPrinterOutline } from '@mdi/js'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSettings } from '@/features/edit-settings'
import { MeterReadings } from '@/features/manage-meter-readings'
import {
  StatementControls,
  statementDays,
  useStatementQuery,
} from '@/features/view-charge-statement'
import { HistoryLimitNotice } from '@/features/view-limits'
import { ChargeStatement } from '@/widgets/charge-statement'

// ChargeStatementPage prints the charges at a place over a month or a quarter, for an
// employer's refund: no shell, so that the page prints as it shows, and its controls
// stay off the paper. The readings of the place's meter are entered here, folded away:
// only an employer who asks for a certified meter's needs them.
const props = defineProps<{ vehicle: string }>()
const { t } = useI18n()
const { place, period, price } = useStatementQuery()
const { settings } = useSettings()
const list = computed(() => ({
  name: 'charges',
  params: { vehicle: props.vehicle },
  query: place.value ? { place: place.value } : {},
}))
const days = computed(() => statementDays(period.value))
// Printed once the statement is there: never a page of controls alone.
const ready = ref(false)
const print = () => window.print()

// Store display preferences only. The period, place and rate stay in the URL.
function preference(name: string) {
  const key = 'runsten.statement.' + name
  const on = ref(false)
  try {
    on.value = localStorage.getItem(key) === 'on'
  } catch {
    // Storage can be blocked by the browser.
  }
  watch(on, (value) => {
    try {
      localStorage.setItem(key, value ? 'on' : 'off')
    } catch {
      // The control still works for the open statement.
    }
  })
  return on
}
const showSource = preference('source')
const showDetails = preference('details')
const measuredOnly = preference('measuredOnly')
</script>

<template>
  <v-main>
    <v-container class="statement-page">
      <div class="no-print">
        <div class="d-flex flex-wrap align-center ga-2 mb-4">
          <v-btn :to="list" :prepend-icon="mdiArrowLeft" variant="text" class="back px-2">
            {{ t('charge.back') }}
          </v-btn>
          <v-spacer />
          <v-btn
            :prepend-icon="mdiPrinterOutline"
            color="primary"
            class="print"
            :disabled="!place || !ready"
            @click="print"
          >
            {{ t('report.print') }}
          </v-btn>
        </div>
        <HistoryLimitNotice />
        <StatementControls :currency="settings?.currency?.code ?? null" class="mb-6" />
        <fieldset v-if="place" class="statement-options mb-4">
          <legend class="text-title-small">{{ t('statement.options') }}</legend>
          <v-checkbox
            v-model="showSource"
            :label="t('statement.showSource')"
            density="compact"
            hide-details
          />
          <v-checkbox
            v-model="showDetails"
            :label="t('statement.showDetails')"
            density="compact"
            hide-details
          />
          <v-checkbox
            v-model="measuredOnly"
            :label="t('statement.measuredOnly')"
            density="compact"
            hide-details
          />
        </fieldset>
        <v-expansion-panels v-if="place && !measuredOnly" variant="accordion" class="meter mb-6">
          <v-expansion-panel>
            <v-expansion-panel-title>{{ t('meter.open') }}</v-expansion-panel-title>
            <v-expansion-panel-text>
              <MeterReadings :place :days />
            </v-expansion-panel-text>
          </v-expansion-panel>
        </v-expansion-panels>
      </div>
      <ChargeStatement
        v-if="place"
        v-model:ready="ready"
        :show-source
        :show-details
        :measured-only
        :vehicle
        :place
        :period
        :price
      />
      <p v-else class="choose-place text-body-large text-medium-emphasis">
        {{ t('statement.choosePlace') }}
      </p>
    </v-container>
  </v-main>
</template>

<style scoped>
.statement-options {
  border: 0;
  background: rgb(var(--v-theme-surface));
  border-radius: var(--v-tile-radius);
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0 1rem;
  padding: 0.75rem 1rem;
}
.statement-options legend {
  float: left;
  width: 100%;
  margin-bottom: 0.25rem;
}
.statement-options .v-checkbox {
  flex: 0 1 auto;
}

.statement-page {
  max-inline-size: 64rem;
}
@media print {
  .no-print {
    display: none !important;
  }
}
</style>
