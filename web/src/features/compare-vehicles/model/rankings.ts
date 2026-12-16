import { readonly, ref } from 'vue'

const key = 'runsten.garage.rankings'
const shown = ref(localStorage.getItem(key) !== 'off')

export const rankingsShown = readonly(shown)

export function showRankings(on: boolean) {
  try {
    localStorage.setItem(key, on ? 'on' : 'off')
  } catch {
    // Keep the setting that will be restored on reload.
    return
  }
  shown.value = on
}
