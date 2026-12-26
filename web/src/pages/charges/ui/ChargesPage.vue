<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue'
import { useI18n } from 'vue-i18n'
import { CsvDownload, ExportActions, ReadingsDownload } from '@/features/export-events'
import { PeriodPicker, usePeriod } from '@/features/filter-period'
import { PlaceSelect, usePlaceFilter } from '@/features/filter-place'
import { useVehicle } from '@/features/select-vehicle'
import { EnergySwitch } from '@/features/switch-energy'
import { HistoryLimitNotice, useLimits } from '@/features/view-limits'
import { AppShell } from '@/widgets/app-shell'
import { PeriodTotals } from '@/widgets/period-totals'
import { ChargeList } from '@/widgets/charge-list'

const props = defineProps<{ vehicle: string }>()
const { t } = useI18n()
const { days, period } = usePeriod()
// A plug-in hybrid also has its refuels.
const { vehicle: details } = useVehicle(() => props.vehicle)
const hybrid = computed(() => details.value?.model.powertrain === 'plugin_hybrid')
const { place, chargeType } = usePlaceFilter()
// The statement is of one place: the list's, unless it is a group outside every place.
const statementQuery = computed(() =>
  place.value && !['elsewhere', 'outside', 'no_position'].includes(place.value)
    ? { place: place.value }
    : {},
)

// The chart comes on demand, with Chart.js: the list shows without waiting for it.
const PeriodChart = defineAsyncComponent(() =>
  import('@/widgets/period-chart').then((m) => m.PeriodChart),
)
const { lacks } = useLimits()
</script>

<template>
  <AppShell :vehicle="vehicle">
    <EnergySwitch v-if="hybrid" :vehicle="vehicle" :query="days" />
    <div class="d-flex flex-wrap align-center justify-space-between ga-3 mb-4">
      <h1 class="text-headline-small">{{ t('charges.title') }}</h1>
      <!-- Every value the vehicle reported is no list of its own: its file sits with
           the lists' ones. -->
      <div class="d-flex flex-wrap align-center ga-2">
        <ExportActions
          v-slot="{ menu }"
          :report="{ name: 'charge-statement', params: { vehicle }, query: statementQuery }"
          link-class="charge-statement-link"
          :label="t('statement.open')"
        >
          <template v-if="period.valid && !lacks('csv')">
            <CsvDownload
              :menu
              kind="charges"
              :vehicle="vehicle"
              :from="period.from"
              :to="period.to"
              :place
              :charge-type
            />
            <ReadingsDownload :menu :vehicle="vehicle" :from="period.from" :to="period.to" />
          </template>
        </ExportActions>
      </div>
    </div>
    <HistoryLimitNotice />
    <!-- The scope, the period, place and charging type. -->
    <div class="d-flex flex-wrap align-start ga-3 mb-4">
      <PeriodPicker />
      <PlaceSelect />
      <v-select
        class="charge-type-select"
        :model-value="chargeType ?? 'any'"
        :items="[
          { title: t('placeFilter.allTypes'), value: 'any' },
          { title: t('placeFilter.ac'), value: 'AC' },
          { title: t('placeFilter.dc'), value: 'DC' },
        ]"
        :label="t('placeFilter.type')"
        variant="solo"
        bg-color="surface"
        density="compact"
        flat
        hide-details
        @update:model-value="chargeType = $event === 'AC' || $event === 'DC' ? $event : undefined"
      />
    </div>
    <!-- An invalid period is told by the picker, and never sent. -->
    <template v-if="period.valid">
      <PeriodTotals
        kind="charges"
        :vehicle="vehicle"
        :from="period.from"
        :to="period.to"
        :place
        :charge-type
      />
      <PeriodChart
        kind="charges"
        :vehicle="vehicle"
        :from="period.from"
        :to="period.to"
        :days
        :place
        :charge-type
      />
      <ChargeList :vehicle="vehicle" :from="period.from" :to="period.to" :place :charge-type />
    </template>
  </AppShell>
</template>

<style scoped>
.charge-type-select {
  min-inline-size: 10rem;
  max-inline-size: 15rem;
}
</style>
