<script setup lang="ts">
import { mdiDelete, mdiLinkVariant } from '@mdi/js'
import { computed, nextTick, ref, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OrphanRefuelCost } from '@/entities/refuel'
import { currencyUnit, useFormat } from '@/shared/lib'
import { ConfirmDialog, FactItem } from '@/shared/ui'
import { useDeleteOrphanRefuelCost } from '../composables/useDeleteOrphanRefuelCost'
import { useOrphanRefuelCosts } from '../composables/useOrphanRefuelCosts'
import AttachOrphanRefuelDialog from './AttachOrphanRefuelDialog.vue'

// OrphanRefuelCosts is OrphanCosts' sibling, for the fuel: the entered costs no refuel
// takes any more, shown only when there is one, to attach to a refuel or delete. The
// dialogs are the section's, not the cards': a card goes once its cost is done with.
const { t } = useI18n()
const f = useFormat()
const { orphans, error } = useOrphanRefuelCosts()
const status = ref('')
const heading = ref<HTMLElement | null>(null)
const attaching = ref<OrphanRefuelCost | null>(null)
const deleting = ref<OrphanRefuelCost | null>(null)
// The button that opened a dialog, for the focus when it closes without a change.
let opener = ''

// Once shown, the section stays when the last one is gone: its dialogs, status and focus
// are there.
const had = ref(false)
watchEffect(() => {
  if (orphans.value?.length) had.value = true
})
const shown = computed(() => had.value || !!error.value)

function amount(o: OrphanRefuelCost): string {
  return o.currency
    ? f.amount(o.amount_minor, currencyUnit(o.currency))
    : t('orphans.noCurrency', { n: o.amount_minor })
}

function openAttach(o: OrphanRefuelCost) {
  status.value = ''
  opener = `orphan-refuel-attach-${o.id}`
  attaching.value = o
}
function openDelete(o: OrphanRefuelCost) {
  status.value = ''
  opener = `orphan-refuel-delete-${o.id}`
  resetDelete()
  deletingAmount.value = amount(o)
  deleting.value = o
}

const {
  deleteOrphanRefuelCost,
  isPending: deletePending,
  error: deleteError,
  reset: resetDelete,
} = useDeleteOrphanRefuelCost()
// The amount the dialog names, kept while it fades out.
const deletingAmount = ref('')
const confirming = computed({
  get: () => !!deleting.value,
  set: (v) => {
    if (!v) void cancelled()
  },
})
async function confirmDelete() {
  if (!deleting.value) return
  try {
    await deleteOrphanRefuelCost(deleting.value.id)
    await done(t('orphans.deleted'))
  } catch {
    // Shown from the error, in the dialog.
  }
}

// Cancelled, the focus goes back to the button that opened the dialog. Done, its card is
// gone: to the section's heading, and the status says what happened.
async function cancelled() {
  attaching.value = null
  deleting.value = null
  await nextTick()
  document.getElementById(opener)?.focus()
}
async function done(said: string) {
  attaching.value = null
  deleting.value = null
  await nextTick()
  heading.value?.focus()
  status.value = said
}
</script>

<template>
  <section v-if="shown" class="orphan-refuel-costs" aria-labelledby="settings-orphan-refuels-title">
    <h3
      id="settings-orphan-refuels-title"
      ref="heading"
      tabindex="-1"
      class="text-title-medium mb-1"
    >
      {{ t('refuelOrphans.title') }}
    </h3>
    <p class="text-body-medium text-medium-emphasis mb-3">{{ t('refuelOrphans.help') }}</p>
    <v-alert v-if="error" type="error" variant="tonal">{{ t('refuelOrphans.error') }}</v-alert>
    <p v-else-if="!orphans?.length" class="none text-body-medium">{{ t('refuelOrphans.none') }}</p>
    <v-card v-for="o in orphans" :key="o.id" class="orphan mb-3">
      <v-card-title tag="h4" class="text-title-medium text-wrap">
        {{ t('refuelOrphans.window', { window: f.bounds(o.window) }) }}
      </v-card-title>
      <v-card-text>
        <dl class="facts">
          <FactItem :label="t('orphans.amount')" :value="amount(o)" />
          <FactItem
            :label="t('refuelOrphans.litres')"
            :value="o.litres === null ? t('refuelOrphans.noLitres') : f.quantity(o.litres, 'l')"
          />
          <FactItem :label="t('orphans.note')" :value="o.note ?? t('orphans.noNote')" />
        </dl>
      </v-card-text>
      <v-card-actions class="flex-wrap ga-2 px-4 pb-4">
        <v-btn
          :id="`orphan-refuel-attach-${o.id}`"
          :prepend-icon="mdiLinkVariant"
          :aria-label="t('refuelOrphans.attach.label', { cost: amount(o) })"
          variant="tonal"
          color="primary"
          class="attach-orphan"
          @click="openAttach(o)"
        >
          {{ t('refuelOrphans.attach.button') }}
        </v-btn>
        <v-btn
          :id="`orphan-refuel-delete-${o.id}`"
          :prepend-icon="mdiDelete"
          :aria-label="t('orphans.delete.label', { cost: amount(o) })"
          variant="text"
          color="error"
          class="delete-orphan"
          @click="openDelete(o)"
        >
          {{ t('orphans.delete.button') }}
        </v-btn>
      </v-card-actions>
    </v-card>
    <p role="status" class="status text-body-medium">{{ status }}</p>
    <AttachOrphanRefuelDialog
      :orphan="attaching"
      @cancel="cancelled"
      @attached="done(t('refuelOrphans.attached'))"
    />
    <ConfirmDialog
      v-model="confirming"
      title-id="delete-orphan-refuel-title"
      :title="t('orphans.delete.title')"
      :text="t('orphans.delete.text', { cost: deletingAmount })"
      :error="deleteError ? t('orphans.delete.error') : undefined"
      :loading="deletePending"
      :cancel="t('orphans.delete.cancel')"
      :confirm="t('orphans.delete.confirm')"
      @confirm="confirmDelete"
    />
  </section>
</template>

<style scoped>
.facts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(12rem, 1fr));
  gap: 1rem;
}
h3:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}
</style>
