import { readonly, ref } from 'vue'

const key = 'runsten.garage.rankings'
const shown = ref(localStorage.getItem(key) !== 'off')

export const rankingsShown = readonly(shown)

export function showRankings(on: boolean) {
  shown.value = on
  localStorage.setItem(key, on ? 'on' : 'off')
}
