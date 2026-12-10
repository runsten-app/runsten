<script setup lang="ts">
import AAOSLoggingImport from './AAOSLoggingImport.vue'
import AximoteImport from './AximoteImport.vue'
import TeslaMateImport from './TeslaMateImport.vue'
import VolvoDataPortalImport from './VolvoDataPortalImport.vue'
import VWDataActImport from './VWDataActImport.vue'

// ImportTiles are one vehicle's sources, each with its form, its import in progress and
// its latest report; ImportSources keeps them alive per vehicle.
defineProps<{
  vehicle: string
  volvo: boolean
  tesla: boolean
  aaos: boolean
  vwGroup: boolean
}>()
</script>

<template>
  <v-card-text class="pt-0">
    <template v-if="tesla">
      <TeslaMateImport :vehicle />
      <v-divider class="my-6" />
    </template>
    <AximoteImport :vehicle />
    <template v-if="volvo">
      <v-divider class="my-6" />
      <VolvoDataPortalImport :vehicle />
    </template>
    <template v-if="aaos">
      <v-divider class="my-6" />
      <AAOSLoggingImport :vehicle />
    </template>
    <template v-if="vwGroup">
      <v-divider class="my-6" />
      <VWDataActImport :vehicle />
    </template>
  </v-card-text>
</template>
