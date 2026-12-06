<script setup lang="ts">
import { defineAsyncComponent } from 'vue'
import { mapsShown, mapTiles, type Credit, type Position } from '@/shared/lib'
import AddressCredits from './AddressCredits.vue'
import type { MapCircle, MapLink, MapMarker, MapSpot } from './map/types'

// MapView is a map, where the instance has tiles and the reader has not hidden the maps;
// nothing otherwise but the credits of the addresses shown beside it, which the map's
// corner holds otherwise. Leaflet is loaded on demand, out of the main bundle.
const MapFrame = defineAsyncComponent(() => import('./map').then((m) => m.MapFrame))
defineProps<{
  label: string
  // hint says, under the map, what pressing it does.
  hint?: string
  markers?: MapMarker[]
  circle?: MapCircle | null
  route?: boolean
  line?: Position[]
  pickable?: boolean
  spots?: MapSpot[]
  links?: MapLink[]
  tall?: boolean
  // credits are those of the addresses shown with the map (useAddressCredits).
  credits?: readonly Credit[]
}>()
defineEmits<{ pick: [position: Position] }>()
const tiles = mapTiles()
</script>

<template>
  <div v-if="tiles && mapsShown" class="map-view">
    <MapFrame
      :tiles
      :label
      :markers
      :circle
      :route
      :line
      :pickable
      :spots
      :links
      :tall
      :credits
      @pick="$emit('pick', $event)"
    />
    <p v-if="hint" class="text-body-small text-medium-emphasis mt-1">{{ hint }}</p>
  </div>
  <AddressCredits v-else-if="credits?.length" :credits />
</template>
