import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { computed, ref, toValue, watch, type MaybeRefOrGetter } from 'vue'
import { fetchSettings, settingsKeys } from '@/entities/settings'
import {
  fetchAximoteVehicles,
  fetchImportJob,
  importAAOSLogging,
  importKeys,
  importTeslaMate,
  importVolvoDataPortal,
  importVWDataAct,
  isActive,
  startAximoteImport,
} from '@/entities/vehicle-import'
import { afterImportChange } from './invalidate'

// pollInterval is how often an active import is read again, in milliseconds.
export const pollInterval = 2000

// useImportJob reads the vehicle's latest import, again every pollInterval while it is
// active. Once it ends, what it imported is read again everywhere.
export function useImportJob(vehicle: MaybeRefOrGetter<string>) {
  const queryClient = useQueryClient()
  const { data, error } = useQuery({
    queryKey: computed(() => importKeys.job(toValue(vehicle))),
    queryFn: () => fetchImportJob(toValue(vehicle)),
    refetchInterval: (query) => (isActive(query.state.data) ? pollInterval : false),
  })
  watch(data, (job, before) => {
    if (job && before?.id === job.id && isActive(before) && !isActive(job))
      void afterImportChange(queryClient, toValue(vehicle))
  })
  return { job: data, error }
}

// useAximoteVehicles asks Aximote for the vehicles of the token's account.
export function useAximoteVehicles(vehicle: MaybeRefOrGetter<string>) {
  const { mutateAsync, data, isPending, error, reset } = useMutation({
    mutationFn: (token: string) => fetchAximoteVehicles(toValue(vehicle), token),
  })
  return { listVehicles: mutateAsync, vehicles: data, isPending, error, reset }
}

// The import hooks read the vehicle once, as the import starts, and carry it to its end:
// the vehicle shown may change while a file is sent (a TeslaMate backup takes minutes),
// and what is read again is the one imported into.
type Into<T> = T & { vehicle: string }

// useStartImport imports an Aximote vehicle's history; the job then shows its progress.
export function useStartImport(vehicle: MaybeRefOrGetter<string>) {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: Into<{ token: string; aximoteVehicle: string }>) =>
      startAximoteImport(p.vehicle, p.token, p.aximoteVehicle),
    onSuccess: (job, p) => queryClient.setQueryData(importKeys.job(p.vehicle), job),
  })
  const startImport = (p: { token: string; aximoteVehicle: string }) =>
    mutateAsync({ ...p, vehicle: toValue(vehicle) })
  return { startImport, isPending, error, reset }
}

// useImportVolvoDataPortal imports the Volvo Data Portal's files; once written, what they
// imported is read again everywhere.
export function useImportVolvoDataPortal(vehicle: MaybeRefOrGetter<string>) {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: Into<{ files: File[] }>) => importVolvoDataPortal(p.vehicle, p.files),
    onSuccess: (_, p) => afterImportChange(queryClient, p.vehicle),
  })
  const importFiles = (files: File[]) => mutateAsync({ files, vehicle: toValue(vehicle) })
  return { importFiles, isPending, error, reset }
}

// useImportAAOSLogging imports AAOS Logging's export; once written, what it imported is
// read again everywhere.
export function useImportAAOSLogging(vehicle: MaybeRefOrGetter<string>) {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: Into<{ exported: File[] }>) => importAAOSLogging(p.vehicle, p.exported),
    onSuccess: (_, p) => afterImportChange(queryClient, p.vehicle),
  })
  const importExport = (exported: File[]) => mutateAsync({ exported, vehicle: toValue(vehicle) })
  return { importExport, isPending, error, reset }
}

// useImportVWDataAct imports the export of the Volkswagen group's EU Data Act portal;
// once written, what it imported is read again everywhere.
export function useImportVWDataAct(vehicle: MaybeRefOrGetter<string>) {
  const queryClient = useQueryClient()
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: Into<{ exported: File }>) => importVWDataAct(p.vehicle, p.exported),
    onSuccess: (_, p) => afterImportChange(queryClient, p.vehicle),
  })
  const importExport = (exported: File) => mutateAsync({ exported, vehicle: toValue(vehicle) })
  return { importExport, isPending, error, reset }
}

// useImportTeslaMate imports a TeslaMate backup; once written, what it imported is read
// again everywhere. phase tells whether the backup is being compressed or sent.
export function useImportTeslaMate(vehicle: MaybeRefOrGetter<string>) {
  const queryClient = useQueryClient()
  const phase = ref<'compressing' | 'sending' | null>(null)
  const { mutateAsync, isPending, error, reset } = useMutation({
    mutationFn: (p: Into<{ backup: File; currency?: string }>) => {
      phase.value = 'compressing'
      return importTeslaMate(p.vehicle, p.backup, p.currency, () => {
        phase.value = 'sending'
      })
    },
    onSuccess: (_, p) => afterImportChange(queryClient, p.vehicle),
    onSettled: () => {
      phase.value = null
    },
  })
  const importBackup = (p: { backup: File; currency?: string }) =>
    mutateAsync({ ...p, vehicle: toValue(vehicle) })
  return { importBackup, isPending, phase, error, reset }
}

// useAccountCurrency is the account's currency, null without one: TeslaMate's costs are
// imported in it, when the user says they are.
export function useAccountCurrency() {
  const { data } = useQuery({ queryKey: settingsKeys.current(), queryFn: fetchSettings })
  return computed(() => data.value?.currency?.code ?? null)
}
