<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { PeriodPicker, usePeriod } from '@/features/filter-period'
import { useVehicle } from '@/features/select-vehicle'
import { EnergySwitch } from '@/features/switch-energy'
import { HistoryLimitNotice } from '@/features/view-limits'
import { AppShell } from '@/widgets/app-shell'
import { RefuelList } from '@/widgets/refuel-list'

const props = defineProps<{ vehicle: string }>()
const { t } = useI18n()
const { days, period } = usePeriod()
const { vehicle: details } = useVehicle(() => props.vehicle)
const hybrid = computed(() => details.value?.model.powertrain === 'plugin_hybrid')
</script>

<template>
  <AppShell :vehicle="vehicle">
    <EnergySwitch v-if="hybrid" :vehicle="vehicle" :query="days" />
    <h1 class="text-headline-small mb-4">{{ t('refuels.title') }}</h1>
    <HistoryLimitNotice />
    <div class="d-flex flex-wrap align-start ga-3 mb-4">
      <PeriodPicker />
    </div>
    <!-- An invalid period is told by the picker, and never sent. -->
    <RefuelList v-if="period.valid" :vehicle="vehicle" :from="period.from" :to="period.to" />
  </AppShell>
</template>
