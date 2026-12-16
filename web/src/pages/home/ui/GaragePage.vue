<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { vehicleLabels, type Vehicle } from '@/entities/vehicle'
import {
  GaragePeriodToggle,
  rankingsShown,
  useGarage,
  useGarageView,
} from '@/features/compare-vehicles'
import { FeatureUnavailable, useLimits } from '@/features/view-limits'
import {
  GarageCompare,
  GarageSpending,
  GarageTiles,
  GarageTotals,
  useVehicleColors,
} from '@/widgets/garage'

// GaragePage is where an account with several vehicles lands: its totals over the period
// (the last 30 days or 12 months), its vehicles side by side, a tile each leading to the
// vehicle's page, then their comparison and the spending per month. A vehicle can be
// hidden from the comparison, for this visit only. Loaded on demand: Chart.js comes with
// it. Where the account's limits refuse the statistics by interval, a period's totals stay:
// only what is split by interval (distance, monthly cost and spending) says it is unavailable.
const props = defineProps<{ vehicles: Vehicle[] }>()
const { t } = useI18n()
const { lacks } = useLimits()
const { period, explicit, preferred } = useGarageView()

const ids = computed(() => props.vehicles.map((v) => v.id))
const labels = computed(() => vehicleLabels(props.vehicles))
const colors = useVehicleColors(ids)
const hidden = ref<string[]>([])
const {
  garage,
  isPending,
  error,
  view,
  choosing,
  monthlyOn: monthly,
} = useGarage(ids, period, {
  monthly: () => !lacks('stats'),
  hidden,
  preferred,
  explicit,
})

// Without the buttons there must be no hidden vehicle to bring back.
watch(rankingsShown, (on) => {
  if (!on) hidden.value = []
})
function toggle(id: string) {
  hidden.value = hidden.value.includes(id)
    ? hidden.value.filter((h) => h !== id)
    : [...hidden.value, id]
}
const compared = computed(() => garage.value.filter((v) => !hidden.value.includes(v.id)))
</script>

<template>
  <div class="garage">
    <div class="head d-flex flex-wrap align-center ga-3">
      <h1 class="text-headline-small garage-title me-auto">{{ t('garage.title') }}</h1>
      <GaragePeriodToggle />
    </div>
    <GarageTotals :garage :period />
    <v-alert v-if="error" type="error" variant="tonal" class="mb-4">{{
      t('garage.error')
    }}</v-alert>
    <v-progress-linear
      v-else-if="isPending"
      indeterminate
      class="mb-2"
      :aria-label="t('stats.loading')"
    />
    <GarageTiles :vehicles :labels :colors :garage :hidden class="mb-10" @toggle="toggle" />
    <GarageCompare
      v-if="compared.length"
      :garage="compared"
      :labels
      :colors
      :period
      :choosing="choosing || (view === 'distance' && isPending)"
      :view
      :monthly
      class="mb-6"
    />
    <p v-else class="text-body-medium text-medium-emphasis mb-6">
      {{ t('garage.compare.nothing') }}
    </p>
    <GarageSpending v-if="monthly" :garage :labels :colors />
    <section v-else class="garage-spending">
      <h2 class="text-title-large mb-3">{{ t('garage.spending.title') }}</h2>
      <FeatureUnavailable feature="stats" />
    </section>
  </div>
</template>

<style scoped>
/* The Garage opens as a vehicle's page does: its title large, on the ground. */
.head {
  padding-block: 16px 24px;
}
.garage-title {
  font-size: 3.5rem;
  font-stretch: 118%;
}
@media (max-width: 599.98px) {
  .garage-title {
    font-size: 2.375rem;
  }
}
</style>
