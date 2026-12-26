<script setup lang="ts">
// FuelPriceCredits credits the average fuel prices where an estimate rests on them, as
// their licence (CC BY 4.0) requires. The bulletin's and the licence's names are theirs,
// in every language.
const bulletin = {
  name: 'Weekly Oil Bulletin',
  url: 'https://energy.ec.europa.eu/data-and-analysis/weekly-oil-bulletin_en',
}
const licence = { name: 'CC BY 4.0', url: 'https://creativecommons.org/licenses/by/4.0/' }
</script>

<template>
  <i18n-t
    keypath="fuelPrice.credits"
    tag="p"
    scope="global"
    class="fuel-price-credits text-body-small text-medium-emphasis"
  >
    <template #bulletin>
      <a :href="bulletin.url" target="_blank" rel="noopener noreferrer">{{ bulletin.name }}</a>
    </template>
    <template #licence>
      <a :href="licence.url" target="_blank" rel="noopener noreferrer">{{ licence.name }}</a>
    </template>
  </i18n-t>
</template>

<style scoped>
.fuel-price-credits a {
  color: inherit;
}
</style>
