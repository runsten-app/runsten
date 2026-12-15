<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue'
import { useI18n } from 'vue-i18n'
import { vehicleTitle } from '@/entities/vehicle'
import { useVehicle } from '@/features/select-vehicle'
import { isApiError } from '@/shared/api'
import { AppShell } from '@/widgets/app-shell'
import { VehicleState } from '@/widgets/vehicle-state'
import { extensionVehicleActions } from '../extensions'

// The page is the vehicle's state now, with what it did over the last day or week: the
// totals of longer periods are the statistics'. The chart comes on demand, with Chart.js:
// the page itself, the first one opened, shows the state without waiting for it.
const SocTimeline = defineAsyncComponent(() =>
  import('@/widgets/soc-timeline').then((m) => m.SocTimeline),
)

const props = defineProps<{ vehicle: string }>()
const { t } = useI18n()
const { vehicle: current, error } = useVehicle(() => props.vehicle)
// The stage's title: the name large, the model and year under it.
const title = computed(() => (current.value ? vehicleTitle(current.value) : null))
// Until its details are read the vehicle is named by its VIN: one word of 17 characters,
// too long for the large face, set smaller in the body's.
const serial = computed(() => !!current.value && title.value?.name === current.value.vin)
</script>

<template>
  <AppShell :vehicle="vehicle">
    <template v-if="isApiError(error, 'not_found')">
      <v-alert type="error" variant="tonal" class="mb-4">{{ t('vehicle.notFound') }}</v-alert>
      <v-btn :to="{ name: 'home' }" variant="tonal" color="primary">{{ t('vehicle.home') }}</v-btn>
    </template>
    <template v-else>
      <!-- The stage opens on the vehicle's name, large, though the bar's menu names it too:
           the page is the car's. -->
      <VehicleState :vehicle="vehicle">
        <template #title>
          <div class="stage-title">
            <h1 :class="['display-name', { 'display-name--serial': serial }]">
              {{ title?.name ?? t('vehicle.title') }}
            </h1>
            <p v-if="title?.model" class="model text-medium-emphasis">{{ title.model }}</p>
          </div>
        </template>
        <template #aside>
          <SocTimeline :vehicle="vehicle" class="h-100" />
        </template>
      </VehicleState>
      <component
        :is="action"
        v-for="(action, i) in extensionVehicleActions"
        :key="i"
        :vehicle="vehicle"
        class="mt-4"
      />
    </template>
  </AppShell>
</template>

<style scoped>
.display-name {
  margin: 0;
  font-family: var(--v-font-display);
  font-stretch: 118%;
  font-size: 3.5rem;
  font-weight: 400;
  line-height: 1;
  letter-spacing: -0.01em;
  overflow-wrap: anywhere;
}
.model {
  margin: 10px 0 0;
  font-size: 1rem;
}
@media (max-width: 599.98px) {
  .display-name {
    font-size: 2.375rem;
  }
}
.display-name.display-name--serial {
  font-family: inherit;
  font-stretch: 100%;
  font-size: 2rem;
  letter-spacing: 0;
}
@media (max-width: 599.98px) {
  .display-name.display-name--serial {
    font-size: 1.5rem;
  }
}
</style>
