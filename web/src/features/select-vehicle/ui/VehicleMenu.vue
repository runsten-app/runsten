<script setup lang="ts">
import { mdiCarCog, mdiCarMultiple, mdiCheck, mdiChevronDown } from '@mdi/js'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, type RouteLocationRaw } from 'vue-router'
import { vehicleLabel, vehicleLabels, VehiclePicture } from '@/entities/vehicle'
import { useVehicle } from '../composables/useVehicle'
import { useVehicles } from '../composables/useVehicles'

// VehicleMenu names the vehicle in the bar, on every page once the account has one: the
// pages under it rely on it rather than repeating its label. It lists the account's
// vehicles, each leading to the same section of the other (a details page to its list, a
// list with its period), the account's pages to its state; then the vehicle's settings.
// Each vehicle's picture goes beside its label, where its vendor gives one. With several
// vehicles, "All vehicles" comes first and leads to the Garage (home), which the menu then
// names; the vehicle's settings are left out there: no vehicle is the page's.
const props = defineProps<{ vehicle: string; garage?: boolean }>()
const { t } = useI18n()
const route = useRoute()
const { vehicles, error } = useVehicles()

const sections: Record<string, string> = {
  vehicle: 'vehicle',
  health: 'health',
  battery: 'battery',
  software: 'software',
  trips: 'trips',
  trip: 'trips',
  charges: 'charges',
  charge: 'charges',
  refuels: 'refuels',
  stats: 'stats',
  vehicleSettings: 'vehicleSettings',
  vehicleHistory: 'vehicleHistory',
}
// The period of a list or the statistics, and the charges' place, the account's;
// nothing else of the query.
const periodic = new Set(['trips', 'charges', 'refuels', 'stats'])

function target(vehicle: string): RouteLocationRaw {
  let name = sections[String(route.name)] ?? 'vehicle'
  // Only a plug-in hybrid has refuels: another vehicle is led to its charges.
  const powertrain = vehicles.value?.find((v) => v.id === vehicle)?.model.powertrain
  if (name === 'refuels' && powertrain !== 'plugin_hybrid') name = 'charges'
  const { from, to, place } = route.query
  if (!periodic.has(name)) return { name, params: { vehicle }, query: {} }
  return {
    name,
    params: { vehicle },
    query: name === 'charges' ? { from, to, place } : { from, to },
  }
}

// In the order of the list, each with its picture when it has one.
const items = computed(() => {
  const list = vehicles.value ?? []
  return [...vehicleLabels(list)].map(([id, title]) => ({
    id,
    title,
    to: target(id),
    vehicle: list.find((v) => v.id === id),
  }))
})
const listed = computed(() => items.value.find((i) => i.id === props.vehicle)?.title)
// The list failed, or lacks it: the vehicle's own read (cached on its pages) still names
// it, so that the way to its settings stays.
const { vehicle: own } = useVehicle(
  () => props.vehicle,
  () => (!!vehicles.value || !!error.value) && !listed.value,
)
const pictured = computed(() => items.value.some((i) => i.vehicle?.sheet?.picture))
const several = computed(() => items.value.length >= 2)
const label = computed(() =>
  props.garage ? t('garage.all') : (listed.value ?? (own.value ? vehicleLabel(own.value) : '')),
)
const shown = computed(() =>
  props.garage
    ? undefined
    : (items.value.find((i) => i.id === props.vehicle)?.vehicle ?? own.value),
)
const current = (id: string) => !props.garage && id === props.vehicle
const name = computed(() => t('vehicle.menu', { label: label.value }))
</script>

<template>
  <v-menu v-if="label" location="bottom start">
    <template #activator="{ props: activator }">
      <v-btn
        v-bind="activator"
        :append-icon="mdiChevronDown"
        :aria-label="name"
        variant="text"
        class="vehicle-menu"
      >
        <VehiclePicture v-if="shown" :vehicle="shown" class="me-2" />
        <span class="text-truncate">{{ label }}</span>
      </v-btn>
    </template>
    <!-- A navigation of links, a landmark of its own out of the page's: each row, the
         divider included, a listitem. -->
    <nav :aria-label="name">
      <v-list density="compact" class="vehicle-list">
        <template v-if="several">
          <div role="listitem">
            <v-list-item
              :to="{ name: 'home' }"
              :title="t('garage.all')"
              :aria-current="garage ? 'true' : undefined"
              :active="false"
              class="garage-item"
            >
              <template #prepend>
                <span v-if="pictured" class="no-picture garage-icon me-3">
                  <v-icon :icon="mdiCarMultiple" />
                </span>
                <v-icon v-else :icon="mdiCarMultiple" class="me-3" />
              </template>
              <template v-if="garage" #append>
                <v-icon :icon="mdiCheck" size="small" />
              </template>
            </v-list-item>
          </div>
          <div role="listitem"><v-divider class="my-1" /></div>
        </template>
        <div v-for="item in items" :key="item.id" role="listitem">
          <v-list-item
            :to="item.to"
            :title="item.title"
            :aria-current="current(item.id) ? 'true' : undefined"
            :active="false"
            class="vehicle-item"
          >
            <!-- Once one has a picture, every label starts at the same place. -->
            <template v-if="pictured" #prepend>
              <VehiclePicture v-if="item.vehicle" :vehicle="item.vehicle" class="me-3" />
              <span v-if="!item.vehicle?.sheet?.picture" class="no-picture me-3" />
            </template>
            <template v-if="current(item.id)" #append>
              <v-icon :icon="mdiCheck" size="small" />
            </template>
          </v-list-item>
        </div>
        <div v-if="!garage" role="listitem"><v-divider class="my-1" /></div>
        <div v-if="!garage" role="listitem">
          <v-list-item
            :to="{ name: 'vehicleSettings', params: { vehicle } }"
            :prepend-icon="mdiCarCog"
            :title="t('vehicleSettings.open')"
            class="vehicle-settings"
          />
        </div>
      </v-list>
    </nav>
  </v-menu>
</template>

<style scoped>
.vehicle-menu {
  max-inline-size: 100%;
  font-size: 1rem;
}
.vehicle-menu :deep(.v-btn__content) {
  min-inline-size: 0;
}
.no-picture {
  display: block;
  inline-size: 3rem;
}
.garage-icon {
  display: flex;
  justify-content: center;
}
.vehicle-list {
  min-inline-size: 16rem;
}
</style>
