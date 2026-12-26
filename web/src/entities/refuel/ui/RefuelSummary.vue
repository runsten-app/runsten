<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { currencyUnit, majorUnits, useFormat, type Spoken } from '@/shared/lib'
import { SpokenText } from '@/shared/ui'
import type { Refuel } from '../model/Refuel'

// RefuelSummary is a refuel in a list: when, where when a place or an address names it,
// how much went in, the tank's levels, and what was paid once entered. The litres are the
// receipt's when entered, else an estimate, marked as such, as is the price per litre
// computed from it. The slot holds what the list lets one do with it.
const props = defineProps<{ refuel: Refuel; day?: string }>()
const { t } = useI18n()
const f = useFormat()

// The filling is somewhere between two readings: a few minutes apart, they are told as
// times, further apart as the interval it happened within.
const vague = 5 * 60_000
const when = computed(() => {
  const b = props.refuel.filled
  return Date.parse(b.before) - Date.parse(b.after) > vague
    ? t('event.between', {
        from: f.time(b.after, props.day),
        to: f.time(b.before, props.day),
      })
    : f.bounds(b, props.day)
})
const where = computed(() => props.refuel.place?.name ?? props.refuel.address)

const estimated = (value: string): Spoken => ({
  text: `≈ ${value}`,
  spoken: t('refuels.about', { value }),
})
const receipt = computed(() => props.refuel.cost?.litres ?? null)
const litres = computed<Spoken>(() => {
  if (receipt.value === null) return estimated(f.quantity(props.refuel.litres, 'l'))
  const v = f.quantity(receipt.value, 'l')
  return { text: v, spoken: v }
})
const levels = computed<Spoken>(() => {
  const { level_before_l: from, level_after_l: to } = props.refuel
  return {
    text: `${f.number(from, 1)} → ${f.quantity(to, 'l')}`,
    spoken: t('refuels.levels', { from: f.quantity(from, 'l'), to: f.quantity(to, 'l') }),
  }
})

const paid = computed(() => {
  const c = props.refuel.cost
  if (!c) return null
  return f.chargeCost({
    currency: c.currency,
    min_minor: c.amount_minor,
    max_minor: c.amount_minor,
  })
})
// Nothing paid has no price.
const price = computed<Spoken | null>(() => {
  const c = props.refuel.cost
  if (!c?.amount_minor) return null
  const unit = currencyUnit(c.currency)
  const v = f.pricePerLitre(
    majorUnits(c.amount_minor, unit.minor_digits) / (c.litres ?? props.refuel.litres),
    unit,
  )
  return c.litres === null ? estimated(v) : { text: v, spoken: v }
})
</script>

<template>
  <div class="refuel-summary">
    <!-- The cost stays at the right on a phone: the text beside it wraps. -->
    <div class="d-flex justify-space-between ga-3">
      <div class="what">
        <p :id="`refuel-when-${refuel.id}`" class="when text-title-medium">{{ when }}</p>
        <p v-if="where" class="where text-body-medium text-medium-emphasis">{{ where }}</p>
        <p class="figures text-body-medium text-medium-emphasis">
          <SpokenText class="litres" :text="litres.text" :spoken="litres.spoken" />{{ ' · '
          }}<SpokenText class="levels" :text="levels.text" :spoken="levels.spoken" />
        </p>
      </div>
      <div v-if="paid" class="paid text-end">
        <p>
          <SpokenText class="cost text-body-large" :text="paid.text" :spoken="paid.spoken" />
        </p>
        <p v-if="price" class="text-body-medium text-medium-emphasis">
          <SpokenText class="price" :text="price.text" :spoken="price.spoken" />
        </p>
      </div>
    </div>
    <slot />
  </div>
</template>

<style scoped>
p {
  margin: 0;
}
.what {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}
.paid {
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
</style>
