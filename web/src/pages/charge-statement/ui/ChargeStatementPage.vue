<script setup lang="ts">
import { mdiArrowLeft, mdiPrinterOutline } from '@mdi/js'
import { computed, ref } from 'vue'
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
        <v-expansion-panels v-if="place" variant="accordion" class="meter mb-6">
          <v-expansion-panel>
            <v-expansion-panel-title>{{ t('meter.open') }}</v-expansion-panel-title>
            <v-expansion-panel-text>
              <MeterReadings :place :days />
            </v-expansion-panel-text>
          </v-expansion-panel>
        </v-expansion-panels>
      </div>
      <ChargeStatement v-if="place" v-model:ready="ready" :vehicle :place :period :price />
      <p v-else class="choose-place text-body-large text-medium-emphasis">
        {{ t('statement.choosePlace') }}
      </p>
    </v-container>
  </v-main>
</template>

<style scoped>
.statement-page {
  max-inline-size: 64rem;
}
@media print {
  .no-print {
    display: none !important;
  }
}
</style>
