import { computed, toValue, type MaybeRefOrGetter } from 'vue'
import { useI18n } from 'vue-i18n'
import { useInstance } from './useInstance'

// useReleaseAttention is the sentence of the dot that tells a newer release, from every
// page: undefined while the instance runs the latest one, or does not check for them
// (RUNSTEN_UPDATE_CHECK), so that it goes once the instance is updated. enabled false (a
// build that leaves the release out): none, and nothing is read.
export function useReleaseAttention(enabled: MaybeRefOrGetter<boolean> = true) {
  const { t } = useI18n()
  const { instance } = useInstance(enabled)
  return computed(() =>
    toValue(enabled) && instance.value?.update ? t('release.attention') : undefined,
  )
}
