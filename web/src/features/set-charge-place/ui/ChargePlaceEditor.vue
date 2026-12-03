<script setup lang="ts">
import { mdiContentSave, mdiMapMarkerRemove, mdiMapMarkerRadius } from '@mdi/js'
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Charge } from '@/entities/charge'
import { isApiError } from '@/shared/api'
import { useDeleteChargePlace } from '../composables/useDeleteChargePlace'
import { usePlaces } from '../composables/usePlaces'
import { useSetChargePlace } from '../composables/useSetChargePlace'

// ChargePlaceEditor sets the place of a charge by hand, when its position put it at the
// wrong one, or at none: one of the account's places, or outside every place. Its tariff,
// its cost and the statistics by place follow. The form opens under its button; saved or
// cancelled, it closes, the focus goes back to its button, and a status region says what
// happened. A place set by hand can be removed: the charge takes the place Runsten finds
// for it again, which the card then shows. A save and a removal never run together. The
// places unread, it says so and offers to read them again.
const props = defineProps<{ vehicle: string; charge: Charge }>()
const { t, locale } = useI18n()
const { places, isError: placesFailed, refetch: readPlaces } = usePlaces()
const { setChargePlace, error, reset } = useSetChargePlace()
const { deleteChargePlace, error: deleteError, reset: resetDelete } = useDeleteChargePlace()
// A save and a removal never run together: the later could undo the earlier. Followed
// here, not by the mutations' isPending, which their reset clears while they run.
const saving = ref(false)
const removing = ref(false)

const byHand = computed(() => props.charge.place_origin === 'hand')
const open = ref(false)
const status = ref('')

// The select's value outside every place: Vuetify shows no item for a null one.
const outside = 'outside'
const choice = ref<string>(outside)
watch(choice, () => {
  status.value = ''
  reset()
})

const items = computed(() => [
  ...[...(places.value ?? [])]
    .sort((a, b) => a.name.localeCompare(b.name, locale.value))
    .map((p) => ({ title: p.name, value: p.id })),
  { title: t('chargePlace.outside'), value: outside },
])

const errorText = computed(() => {
  const e = error.value ?? deleteError.value
  if (!e) return null
  if (isApiError(e, 'not_found')) return t('chargePlace.error.notFound')
  if (isApiError(e, 'unavailable') || isApiError(e, 'network'))
    return t('chargePlace.error.unavailable')
  return t('chargePlace.error.internal')
})

const toggleId = 'charge-place-toggle'
const selectId = 'charge-place-select'
async function focusToggle() {
  await nextTick()
  document.getElementById(toggleId)?.focus()
}

// The form starts from the charge's place, and focuses its field once shown.
async function openForm() {
  choice.value = props.charge.place?.id ?? outside
  open.value = true
  await nextTick()
  reset()
  resetDelete()
  status.value = ''
  document.getElementById(selectId)?.focus()
}

async function close(said = '') {
  open.value = false
  await focusToggle()
  status.value = said
}

async function submit() {
  saving.value = true
  try {
    await setChargePlace({
      vehicle: props.vehicle,
      id: props.charge.id,
      place: choice.value === outside ? null : choice.value,
    })
    await close(t('chargePlace.saved'))
  } catch {
    // Shown from the error, under the form.
  } finally {
    saving.value = false
  }
}

async function removePlace() {
  status.value = ''
  reset()
  removing.value = true
  try {
    await deleteChargePlace({ vehicle: props.vehicle, id: props.charge.id })
    open.value = false
    await focusToggle()
    status.value = t('chargePlace.removed')
  } catch {
    // Shown from the error.
  } finally {
    removing.value = false
  }
}
</script>

<template>
  <div class="charge-place-editor">
    <div class="d-flex flex-wrap ga-2">
      <v-btn
        :id="toggleId"
        :prepend-icon="mdiMapMarkerRadius"
        :aria-expanded="open ? 'true' : 'false'"
        :aria-controls="open ? 'charge-place-form' : undefined"
        variant="tonal"
        color="primary"
        :disabled="removing"
        class="toggle"
        @click="open ? close() : openForm()"
      >
        {{ t('chargePlace.change') }}
      </v-btn>
      <v-btn
        v-if="byHand && !open"
        :prepend-icon="mdiMapMarkerRemove"
        :loading="removing"
        :disabled="saving"
        variant="text"
        color="primary"
        class="remove-place"
        @click="removePlace"
      >
        {{ t('chargePlace.remove') }}
      </v-btn>
    </div>

    <v-form
      v-if="open"
      id="charge-place-form"
      class="charge-place-form mt-4"
      novalidate
      @submit.prevent="submit"
    >
      <p class="text-body-medium mb-3">{{ t('chargePlace.help') }}</p>
      <v-alert v-if="placesFailed" type="warning" variant="tonal" class="places-error mb-3">
        {{ t('chargePlace.placesError') }}
        <template #append>
          <v-btn variant="text" class="read-places" @click="readPlaces()">
            {{ t('chargePlace.retry') }}
          </v-btn>
        </template>
      </v-alert>
      <v-select
        :id="selectId"
        v-model="choice"
        :items
        :label="t('chargePlace.label')"
        class="place mb-2"
        hide-details
      />
      <div class="d-flex flex-wrap ga-3 mt-2">
        <v-btn
          type="submit"
          color="primary"
          :prepend-icon="mdiContentSave"
          :loading="saving"
          class="save"
        >
          {{ t('chargePlace.save') }}
        </v-btn>
        <v-btn variant="text" class="cancel" @click="close()">{{ t('chargePlace.cancel') }}</v-btn>
      </div>
    </v-form>
    <v-alert v-if="errorText" type="error" variant="tonal" class="place-error mt-3">
      {{ errorText }}
    </v-alert>
    <p role="status" class="status text-body-medium mt-2">{{ status }}</p>
  </div>
</template>

<style scoped>
.place {
  max-width: 24rem;
}
</style>
