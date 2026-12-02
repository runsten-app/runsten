import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { computed, toValue, watch, type MaybeRefOrGetter } from 'vue'
import {
  createWebhook,
  deleteWebhook,
  fetchWebhookDeliveries,
  fetchWebhooks,
  rotateWebhookSecret,
  testWebhook,
  updateWebhook,
  webhookKeys,
  type WebhookCreate,
  type WebhookDelivery,
  type WebhookList,
  type WebhookUpdate,
} from '@/entities/webhook'

// pendingEvery is how often the deliveries of an address are read again while one waits
// to be attempted: the collector posts a test within seconds.
const pendingEvery = 5_000

// useWebhooks lists the account's addresses, and whether the instance sends to the
// Internet only.
export function useWebhooks() {
  const { data, isPending, error } = useQuery({
    queryKey: webhookKeys.list(),
    queryFn: fetchWebhooks,
  })
  return { webhooks: data, isPending, error }
}

// useCreateWebhook adds an address: its secret is in the answer only.
export function useCreateWebhook() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (body: WebhookCreate) => createWebhook(body),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: webhookKeys.list() }),
  })
  return { createWebhook: mutateAsync, isPending, error, reset }
}

// useUpdateWebhook replaces what the user sets of an address.
export function useUpdateWebhook() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: { id: string; body: WebhookUpdate }) => updateWebhook(p.id, p.body),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: webhookKeys.list() }),
  })
  return { updateWebhook: mutateAsync, isPending, error, reset }
}

// useDeleteWebhook removes an address, its deliveries with it.
export function useDeleteWebhook() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (id: string) => deleteWebhook(id),
    onSuccess: (_, id) => {
      queryClient.removeQueries({ queryKey: webhookKeys.deliveries(id) })
      return queryClient.invalidateQueries({ queryKey: webhookKeys.list() })
    },
  })
  return { deleteWebhook: mutateAsync, isPending, error, reset }
}

// useRotateWebhookSecret replaces the secret: the new one is in the answer only.
export function useRotateWebhookSecret() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (id: string) => rotateWebhookSecret(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: webhookKeys.list() }),
  })
  return { rotateWebhookSecret: mutateAsync, isPending, error, reset }
}

// useTestWebhook queues a test event: its delivery shows in the address's deliveries.
export function useTestWebhook() {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (id: string) => testWebhook(id),
    onSuccess: (_, id) => queryClient.invalidateQueries({ queryKey: webhookKeys.deliveries(id) }),
  })
  return { testWebhook: mutateAsync, isPending, error, reset }
}

// waiting: a delivery is still to be attempted.
export const waiting = (ds: WebhookDelivery[] | undefined) =>
  !!ds?.some((d) => d.state === 'pending')

// useWebhookDeliveries are the latest deliveries of an address, read again every few
// seconds while one is pending. A delivery abandoned may have disabled its address (a
// 410, five days of failures): when the addresses as read last still have it enabled,
// they are read again, whenever the delivery ended, before the first read included.
export function useWebhookDeliveries(id: MaybeRefOrGetter<string>) {
  const queryClient = useQueryClient()
  const { data, isPending, error } = useQuery({
    queryKey: computed(() => webhookKeys.deliveries(toValue(id))),
    queryFn: () => fetchWebhookDeliveries(toValue(id)),
    refetchInterval: (query) => (waiting(query.state.data) ? pendingEvery : false),
  })
  watch(data, (ds) => {
    if (!ds?.some((d) => d.state === 'abandoned')) return
    const list = queryClient.getQueryData<WebhookList>(webhookKeys.list())
    const w = list?.items.find((x) => x.id === toValue(id))
    if (w && w.disabled_at === null)
      void queryClient.invalidateQueries({ queryKey: webhookKeys.list(), exact: true })
  })
  return { deliveries: data, isPending, error }
}
