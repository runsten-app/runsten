import { useMutation, useQueryClient } from '@tanstack/vue-query'
import {
  applyReceiptImport,
  chargeKeys,
  previewReceiptImport,
  type ReceiptApplyItem,
} from '@/entities/charge'
import { placeKeys } from '@/entities/place'
import { statsKeys } from '@/entities/stats'
import { tripKeys } from '@/entities/trip'
import { browserTimeZone } from '@/shared/lib'

export function usePreviewReceipts() {
  const m = useMutation({
    mutationFn: (files: File[]) => previewReceiptImport(files, browserTimeZone()),
  })
  return {
    previewReceipts: m.mutateAsync,
    isPending: m.isPending,
    error: m.error,
    reset: m.reset,
  }
}

export function useApplyReceipts() {
  const queryClient = useQueryClient()
  const m = useMutation({
    mutationFn: (items: ReceiptApplyItem[]) => applyReceiptImport(items),
    onSuccess: async () => {
      await Promise.all(
        [
          chargeKeys.all(),
          chargeKeys.details(),
          chargeKeys.orphans(),
          placeKeys.unpricedAll(),
          statsKeys.every(),
          tripKeys.all(),
          tripKeys.details(),
        ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
      )
    },
  })
  return {
    applyReceipts: m.mutateAsync,
    isPending: m.isPending,
    error: m.error,
    reset: m.reset,
  }
}
