<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OrphanRefuelCost, Refuel } from '@/entities/refuel'
import { isApiError } from '@/shared/api'
import { useFormat } from '@/shared/lib'
import { useAttachOrphanRefuelCost } from '../composables/useAttachOrphanRefuelCost'
import { useCandidateRefuels } from '../composables/useCandidateRefuels'

// AttachOrphanRefuelDialog gives the orphaned cost it is given (open while there is one) to a
// refuel the user picks among those of its vehicle around its window (candidatePeriod),
// newest first. Nothing is picked for them: several refuels may fit, which is why the
// cost was left without one. It is the section's, not the card's: it stays mounted when
// the card goes, and says it attached the cost.
const props = defineProps<{ orphan: OrphanRefuelCost | null }>()
const emit = defineEmits<{ cancel: []; attached: [] }>()
const { t } = useI18n()
const f = useFormat()

// What the dialog shows while it fades out, once orphan is null.
const current = ref<OrphanRefuelCost | null>(props.orphan)
// Each opening starts afresh: nothing chosen, no error.
watch(
  () => props.orphan,
  (o) => {
    if (!o) return
    current.value = o
    chosen.value = null
    reset()
  },
)
const chosen = ref<string | null>(null)
const {
  refuels,
  isPending,
  error: loadError,
} = useCandidateRefuels(
  () => current.value,
  () => !!props.orphan,
)
const { attachOrphanRefuelCost, isPending: attaching, error, reset } = useAttachOrphanRefuelCost()

// option tells a refuel apart from its neighbours: when, about how much, and its cost.
function option(r: Refuel): string {
  const parts = [f.bounds(r.filled), f.quantity(r.cost?.litres ?? r.litres, 'l')]
  if (r.cost) {
    const { currency, amount_minor } = r.cost
    const cost = f.chargeCost({ currency, min_minor: amount_minor, max_minor: amount_minor }).text
    parts.push(t('refuelOrphans.attach.entered', { cost }))
  }
  return parts.join(' · ')
}

const message = computed(() => {
  const e = error.value
  if (!e) return ''
  if (isApiError(e, 'refuel_has_cost')) return t('refuelOrphans.attach.hasCost')
  if (isApiError(e, 'not_found')) return t('refuelOrphans.attach.notFound')
  return t('refuelOrphans.attach.error')
})

async function attach() {
  const o = current.value
  if (!o || !chosen.value) return
  try {
    await attachOrphanRefuelCost({ orphan: o.id, vehicle: o.vehicle_id, refuel: chosen.value })
    emit('attached')
  } catch {
    // Shown from error.
  }
}
</script>

<template>
  <v-dialog
    :model-value="!!orphan"
    max-width="36rem"
    aria-labelledby="attach-orphan-refuel-title"
    @update:model-value="(v: boolean) => !v && emit('cancel')"
  >
    <v-card>
      <v-card-title id="attach-orphan-refuel-title" tag="h2" class="text-title-large text-wrap">
        {{ t('refuelOrphans.attach.title') }}
      </v-card-title>
      <v-card-text v-if="current">
        <p class="text-body-medium mb-4">
          {{ t('refuelOrphans.attach.help', { window: f.bounds(current.window) }) }}
        </p>
        <v-alert v-if="loadError" type="error" variant="tonal">
          {{ t('refuelOrphans.attach.loadError') }}
        </v-alert>
        <v-progress-linear
          v-else-if="isPending"
          indeterminate
          :aria-label="t('refuelOrphans.attach.loading')"
        />
        <p v-else-if="!refuels?.length" class="none text-body-medium">
          {{ t('refuelOrphans.attach.none') }}
        </p>
        <v-radio-group
          v-else
          v-model="chosen"
          :label="t('refuelOrphans.attach.choose')"
          hide-details
          class="candidates"
          @update:model-value="reset"
        >
          <v-radio v-for="r in refuels" :key="r.id" :value="r.id" :label="option(r)" />
        </v-radio-group>
        <v-alert v-if="message" type="error" variant="tonal" class="mt-4">{{ message }}</v-alert>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="emit('cancel')">{{ t('refuelOrphans.attach.cancel') }}</v-btn>
        <v-btn
          color="primary"
          variant="flat"
          :disabled="!chosen"
          :loading="attaching"
          class="confirm-attach"
          @click="attach"
        >
          {{ t('refuelOrphans.attach.confirm') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
