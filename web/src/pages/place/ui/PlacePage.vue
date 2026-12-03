<script setup lang="ts">
import { mdiArrowLeft } from '@mdi/js'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import type { Place } from '@/entities/place'
import { vehicleLabels } from '@/entities/vehicle'
import { PlaceForm, usePlace } from '@/features/edit-place'
import { MeterReadings } from '@/features/manage-meter-readings'
import { useSettings } from '@/features/edit-settings'
import { useVehicles } from '@/features/select-vehicle'
import { isApiError } from '@/shared/api'
import { SubNav } from '@/shared/ui'
import { AppShell } from '@/widgets/app-shell'
import VehiclePosition from './VehiclePosition.vue'

// PlacePage edits a place, or creates one (place undefined), at lat and lon when given. A
// saved place has two areas, each a route, as a vehicle's settings: the place (its
// position, its trips' rule, its tariff), and its meter's readings, entered at any time.
const props = defineProps<{
  place?: string
  lat?: number
  lon?: number
  area?: 'place' | 'meter'
}>()
const { t } = useI18n()
const router = useRouter()
const { place: current, error } = usePlace(() => props.place)
// The form checks the API's limits, from the settings: it waits for them.
const { settings, error: settingsError } = useSettings()
const { vehicles } = useVehicles()
const labels = computed(() => [...vehicleLabels(vehicles.value ?? [])])

const settingsRoute = { name: 'settings' }

// A new place, once saved, takes its ID in the URL: the same form stays, with its focus.
const created = ref<string>()
const formKey = computed(() => (props.place === created.value ? 'new' : (props.place ?? 'new')))
async function saved(p: Place) {
  if (props.place !== undefined) return
  created.value = p.id
  await router.replace({ name: 'place', params: { place: p.id }, query: {} })
}
const title = computed(() => current.value?.name ?? t('place.newTitle'))
const areas = computed(() =>
  current.value
    ? [
        {
          to: { name: 'place', params: { place: current.value.id } },
          label: t('place.area.place'),
        },
        {
          to: { name: 'placeMeter', params: { place: current.value.id } },
          label: t('place.area.meter'),
        },
      ]
    : [],
)
</script>

<template>
  <AppShell>
    <v-btn
      :to="settingsRoute"
      :active="false"
      :prepend-icon="mdiArrowLeft"
      variant="text"
      class="back mb-2 px-2"
    >
      {{ t('place.back') }}
    </v-btn>
    <v-alert v-if="isApiError(error, 'not_found')" type="error" variant="tonal">
      {{ t('place.notFound') }}
    </v-alert>
    <v-alert v-else-if="error || settingsError" type="error" variant="tonal">
      {{ t('place.error.load') }}
    </v-alert>
    <v-progress-linear
      v-else-if="!settings || (place !== undefined && !current && !created)"
      indeterminate
      :aria-label="t('place.loading')"
    />
    <template v-else>
      <h1 class="text-headline-small mb-4 title">{{ title }}</h1>
      <div :class="{ areas: areas.length }">
        <SubNav v-if="areas.length" :label="t('place.areas')" :items="areas" class="area-nav" />
        <div class="area">
          <v-card v-if="current && area === 'meter'" flat class="meter">
            <v-card-text class="pt-5">
              <MeterReadings :place="current.id" />
            </v-card-text>
          </v-card>
          <template v-else>
            <PlaceForm
              :key="formKey"
              :place="current ?? null"
              :currency="settings.currency"
              :limits="settings.limits"
              :default-efficiency="settings.default_efficiency"
              :lat
              :lon
              @saved="saved"
              @deleted="router.push(settingsRoute)"
            >
              <template #position="{ setPosition }">
                <VehiclePosition
                  v-for="[id, label] in labels"
                  :key="id"
                  :vehicle="id"
                  :label
                  @pick="(p) => setPosition(p, label)"
                />
              </template>
            </PlaceForm>
          </template>
        </div>
      </div>
    </template>
  </AppShell>
</template>

<style scoped>
.title {
  overflow-wrap: anywhere;
}
/* The areas beside the content from md up, as a vehicle's settings; above it on a phone. */
.areas {
  display: grid;
  gap: 16px 32px;
}
@media (min-width: 960px) {
  .areas {
    grid-template-columns: 220px minmax(0, 1fr);
    align-items: start;
  }
}
.area {
  min-width: 0;
}
/* The form's first heading on the line of the first link beside it, their centres level, as
   a vehicle's settings; the meter's tile level with the link's top. */
.areas :deep(#place-details-title) {
  margin-top: 0;
}
@media (min-width: 960px) {
  .areas :deep(#place-details-title) {
    padding-top: 6px;
  }
}
</style>
