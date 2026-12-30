import { useInfiniteQuery } from '@tanstack/vue-query'
import { computed, toValue, type MaybeRefOrGetter } from 'vue'
import { fetchRefuels, refuelKeys } from '@/entities/refuel'

// useRefuels reads the refuels of a vehicle in a period (RFC 3339 instants, either open),
// newest first, a page at a time: loadMore asks the next one while there is one.
export function useRefuels(
  vehicle: MaybeRefOrGetter<string>,
  from: MaybeRefOrGetter<string | undefined>,
  to: MaybeRefOrGetter<string | undefined>,
) {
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
