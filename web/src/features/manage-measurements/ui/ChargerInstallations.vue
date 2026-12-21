<script setup lang="ts">
import { ref, watch } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { chargeKeys, fetchInstallations, changeInstallation } from '@/entities/charge'
import { fetchPlaces, placeKeys } from '@/entities/place'

const { t } = useI18n()
const open = ref(false)
const { data: places, error: placeError } = useQuery({
  enabled: open,
  queryKey: placeKeys.list(),
  queryFn: fetchPlaces,
})
const { data, error, refetch, isFetching } = useQuery({
  enabled: open,
  queryKey: chargeKeys.installations(),
  queryFn: fetchInstallations,
  refetchOnMount: 'always',
})
const name = ref('')
const place = ref('')
const source = ref('ha')
const code = ref('')
const busy = ref(false)
const failed = ref(false)
const copied = ref(false)
const confirm = ref<{ action: 'rotate' | 'revoke'; id: string }>()
watch(open, () => {
  code.value = ''
  confirm.value = undefined
  if (open.value) void refetch()
})
watch(code, (value, _, cleanup) => {
  copied.value = false
  if (!value) return
  const timer = setTimeout(() => {
    code.value = ''
  }, 900000)
  cleanup(() => clearTimeout(timer))
})
async function change(input: Parameters<typeof changeInstallation>[0]) {
  if (busy.value) return
  busy.value = true
  failed.value = false
  code.value = ''
  try {
    const result = await changeInstallation(input)
    if (open.value) code.value = result.code
    confirm.value = undefined
    if (input.action === 'create') name.value = ''
    await refetch()
  } catch {
    failed.value = true
  } finally {
    busy.value = false
  }
}
function closeCode() {
  code.value = ''
  void refetch()
}
async function copy() {
  try {
    await navigator.clipboard.writeText(code.value)
    copied.value = true
  } catch {
    document.getElementById('charger-code')?.focus()
  }
}
</script>
<template>
  <details @toggle="open = ($event.target as HTMLDetailsElement).open">
    <summary class="text-title-medium">{{ t('installations.title') }}</summary>
    <p class="text-body-small text-medium-emphasis my-2">{{ t('installations.help') }}</p>
    <v-alert v-if="failed || error || placeError" type="error" variant="tonal">{{
      t('readings.error')
    }}</v-alert>
    <v-progress-linear v-if="isFetching" indeterminate :aria-label="t('installations.title')" />
    <section v-for="item in data" :key="item.id" class="my-4">
      <strong>{{ item.name }}</strong> · {{ places?.find((p) => p.id === item.place)?.name }} ·
      {{ item.source }} ·
      {{
        item.status === 'paired'
          ? t('installations.paired')
          : item.status === 'pending'
            ? t('installations.pending')
            : t('installations.inactive')
      }}
      <div v-if="confirm?.id === item.id">
        <p>{{ t('installations.warning') }}</p>
        <v-btn variant="tonal" :disabled="busy" @click="change(confirm)">{{
          confirm.action === 'rotate' ? t('installations.rotate') : t('installations.revoke')
        }}</v-btn>
        <v-btn variant="text" @click="confirm = undefined">{{ t('chargeCost.cancel') }}</v-btn>
      </div>
      <div v-else>
        <v-btn
          variant="text"
          :disabled="busy"
          @click="confirm = { id: item.id, action: 'rotate' }"
          >{{ t('installations.rotate') }}</v-btn
        >
        <v-btn
          v-if="item.status !== 'inactive'"
          variant="text"
          :disabled="busy"
          @click="confirm = { id: item.id, action: 'revoke' }"
          >{{ t('installations.revoke') }}</v-btn
        >
      </div>
    </section>
    <div v-if="code" role="status" class="my-3">
      <p>{{ t('installations.once') }}</p>
      <textarea
        id="charger-code"
        :aria-label="t('installations.code')"
        class="w-100 pa-2"
        rows="4"
        readonly
        :value="code"
        @focus="($event.target as HTMLTextAreaElement).select()"
      />
      <v-btn variant="tonal" @click="copy">{{
        copied ? t('installations.copied') : t('installations.copy')
      }}</v-btn>
      <v-btn variant="text" @click="closeCode">{{ t('shortcuts.close') }}</v-btn>
    </div>
    <form
      v-else-if="places?.length"
      class="d-flex flex-wrap ga-2 align-center mt-4"
      @submit.prevent="change({ action: 'create', name: name.trim(), place, source })"
    >
      <v-text-field
        v-model="name"
        :label="t('installations.name')"
        maxlength="80"
        required
        hide-details
      />
      <v-select
        v-model="place"
        :items="places"
        item-title="name"
        item-value="id"
        :label="t('installations.place')"
        hide-details
      />
      <v-text-field
        v-model="source"
        :label="t('installations.source')"
        maxlength="64"
        required
        hide-details
      />
      <v-btn
        type="submit"
        variant="tonal"
        :disabled="busy || !name.trim() || !place || !/^[A-Za-z0-9_-]{1,64}$/.test(source)"
        >{{ t('installations.create') }}</v-btn
      >
    </form>
  </details>
</template>
<style scoped>
summary {
  cursor: pointer;
}
.v-input {
  min-width: 10rem;
}
textarea {
  font: inherit;
  overflow-wrap: anywhere;
  border: 1px solid currentColor;
  border-radius: 8px;
}
</style>
