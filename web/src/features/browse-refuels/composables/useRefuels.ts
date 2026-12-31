import { useInfiniteQuery } from '@tanstack/vue-query'
import { computed, toValue, type MaybeRefOrGetter } from 'vue'
import { fetchRefuels, refuelKeys } from '@/entities/refuel'

// An estimate is pending while the server still reads the average prices, or asks for the
// refuel's address, so its country: it then appears by itself. Such a list is read again,
// for a while only.
const pendingEvery = 10_000
const pendingFor = 2 * 60_000

// useRefuels reads the refuels of a vehicle in a period (RFC 3339 instants, either open),
// newest first, a page at a time: loadMore asks the next one while there is one.
export function useRefuels(
  vehicle: MaybeRefOrGetter<string>,
  from: MaybeRefOrGetter<string | undefined>,
  to: MaybeRefOrGetter<string | undefined>,
) {
  // The pending refuels the reads are for, and since when: another one, or another
  // period's, is given its own time.
  let awaited = ''
  let since = 0
  const q = useInfiniteQuery({
    queryKey: computed(() => refuelKeys.list(toValue(vehicle), toValue(from), toValue(to))),
    queryFn: ({ pageParam }) =>
      fetchRefuels(toValue(vehicle), {
        from: toValue(from),
        to: toValue(to),
        cursor: pageParam,
      }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (p) => p.next_cursor ?? undefined,
    refetchInterval: (query) => {
      const pending = query.state.data?.pages
        .flatMap((p) => p.items)
        .filter((r) => r.estimate_gap === 'pending')
        .map((r) => r.id)
      const now = pending?.length ? [query.queryHash, ...pending].join() : ''
      if (now !== awaited) {
        awaited = now
        since = Date.now()
      }
      return now && Date.now() - since < pendingFor ? pendingEvery : false
    },
  })
  return {
    refuels: computed(() => q.data.value?.pages.flatMap((p) => p.items) ?? []),
    isPending: q.isPending,
    error: q.error,
    hasMore: q.hasNextPage,
    loadMore: () => q.fetchNextPage(),
    isLoadingMore: q.isFetchingNextPage,
    loadMoreFailed: q.isFetchNextPageError,
  }
}
