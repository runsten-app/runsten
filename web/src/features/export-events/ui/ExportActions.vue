<script setup lang="ts">
import { mdiDotsVertical, mdiPrinterOutline } from '@mdi/js'
import { useI18n } from 'vue-i18n'
import type { RouteLocationRaw } from 'vue-router'
import { useDisplay } from 'vuetify'

defineProps<{ report: RouteLocationRaw; label: string; linkClass: string }>()
const { t } = useI18n()
const { xs } = useDisplay()
</script>

<template>
  <v-menu v-if="xs" location="bottom end" max-width="calc(100vw - 32px)">
    <template #activator="{ props }">
      <v-btn
        v-bind="props"
        :icon="mdiDotsVertical"
        variant="text"
        class="export-menu"
        :aria-label="t('exportMenu')"
      />
    </template>
    <nav :aria-label="t('exportMenu')">
      <v-list class="export-list">
        <div role="listitem">
          <v-list-item :to="report" :prepend-icon="mdiPrinterOutline" :class="linkClass">
            {{ label }}
          </v-list-item>
        </div>
        <slot :menu="true" />
      </v-list>
    </nav>
  </v-menu>
  <template v-else>
    <v-btn :to="report" :prepend-icon="mdiPrinterOutline" variant="tonal" :class="linkClass">
      {{ label }}
    </v-btn>
    <slot :menu="false" />
  </template>
</template>
