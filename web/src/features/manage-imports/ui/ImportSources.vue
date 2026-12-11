<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import ImportTiles from './ImportTiles.vue'

// ImportSources adds to a vehicle's history: from Aximote, for a Volvo from the files of
// the Volvo Data Portal, for a Tesla from a TeslaMate backup, for a car with Google
// built-in from AAOS Logging's export, for a car of the Volkswagen group from the export
// of its EU Data Act portal. One tile, each source a part of it with its latest
// report and its form; what was imported is listed apart (ImportList). The page stays
// while another vehicle is shown: each vehicle has its own tiles, so that a report, a
// status, an error or an import pending stays with the vehicle it was sent for.
const props = withDefaults(
  defineProps<{
    vehicle: string
    volvo?: boolean
    tesla?: boolean
    aaos?: boolean
    vwGroup?: boolean
  }>(),
  // AAOS Logging runs on cars with Google built-in, which no Tesla is.
  { volvo: true, tesla: false, aaos: (p: { tesla?: boolean }) => !p.tesla, vwGroup: false },
)
const { t } = useI18n()
const titleId = 'import-sources-title'
</script>

<template>
  <v-card tag="section" class="import-sources" :aria-labelledby="titleId">
    <v-card-title :id="titleId" tag="h3" class="text-title-large">
      {{ t('imports.addTitle') }}
    </v-card-title>
    <!-- Each vehicle's tiles, kept while another is shown: an import outlives the switch,
         and coming back finds it pending, then its report or its error. -->
    <KeepAlive>
      <ImportTiles :key="props.vehicle" :vehicle="props.vehicle" :volvo :tesla :aaos :vw-group />
    </KeepAlive>
  </v-card>
</template>
