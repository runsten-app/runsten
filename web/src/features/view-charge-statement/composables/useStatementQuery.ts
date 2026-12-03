import { computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  defaultPeriod,
  parsePrice,
  parseStatementPeriod,
  statementPeriodKey,
  type StatementPeriod,
} from '../model/statementPeriod'

// A place's ID: a statement is of a place, never of the charges outside every place.
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

// useStatementQuery is what a statement shows, kept in the URL: the place, the period
// (the last month over by default) and the price per kWh as typed. A statement can be
// made again, or shared, from its link.
export function useStatementQuery() {
  const route = useRoute()
  const router = useRouter()
  const place = computed(() => {
    const p = route.query.place
    return typeof p === 'string' && uuid.test(p) ? p.toLowerCase() : undefined
  })
  const period = computed(
    () => parseStatementPeriod(route.query.period) ?? defaultPeriod(new Date()),
  )
  // A link without a valid period takes the default one into the URL: opened next month,
  // it still shows the same statement.
  watch(
    () => route.query.period,
    (p) => {
      if (!parseStatementPeriod(p))
        void router.replace({ query: { ...route.query, period: statementPeriodKey(period.value) } })
    },
    { immediate: true },
  )
  const priceText = computed(() => (typeof route.query.price === 'string' ? route.query.price : ''))
  const price = computed(() => parsePrice(priceText.value))

  // Replace, as the lists' filters: going back leaves the statement.
  const set = (q: Record<string, string | undefined>) =>
    router.replace({ query: { ...route.query, ...q } })
  return {
    place,
    period,
    priceText,
    price,
    setPlace: (p: string) => set({ place: p }),
    setPeriod: (p: StatementPeriod) => set({ period: statementPeriodKey(p) }),
    setPrice: (s: string) => set({ price: s.trim() || undefined }),
  }
}
