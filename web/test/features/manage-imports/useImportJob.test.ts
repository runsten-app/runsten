import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import { tripKeys } from '@/entities/trip'
import { importKeys } from '@/entities/vehicle-import'
import {
  useImportAAOSLogging,
  useImportTeslaMate,
  useImportVolvoDataPortal,
  useImportVWDataAct,
  useStartImport,
} from '@/features/manage-imports/composables/useImportJob'
import { useDeleteImport } from '@/features/manage-imports/composables/useImports'
import { withSetup } from '@test/utils'

const api = vi.hoisted(() => ({
  deleteImport: vi.fn(),
  importAAOSLogging: vi.fn(),
  importTeslaMate: vi.fn(),
  importVolvoDataPortal: vi.fn(),
  importVWDataAct: vi.fn(),
  startAximoteImport: vi.fn(),
}))
vi.mock('@/entities/vehicle-import', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle-import')>()),
  ...api,
}))

beforeEach(() => {
  for (const f of Object.values(api)) f.mockReset()
})

// pending is a promise the test settles once the vehicle shown has changed.
function pending<T>() {
  let settle: (v: T) => void = () => {}
  const promise = new Promise<T>((resolve) => {
    settle = resolve
  })
  return { promise, settle }
}

const file = new File(['{}'], 'export.zip')
const keys = (spy: { mock: { calls: unknown[][] } }) =>
  spy.mock.calls.map(([f]) => JSON.stringify((f as { queryKey?: unknown })?.queryKey))

// Each file import, sent into the first vehicle, ends once the second one is shown.
type Start = (arg: never) => Promise<unknown>
const imports: Record<
  string,
  { api: typeof api.importAAOSLogging; use: (v: () => string) => Start; arg: unknown }
> = {
  'the Volvo Data Portal': {
    api: api.importVolvoDataPortal,
    use: (v) => useImportVolvoDataPortal(v).importFiles,
    arg: [file],
  },
  'AAOS Logging': {
    api: api.importAAOSLogging,
    use: (v) => useImportAAOSLogging(v).importExport,
    arg: [file],
  },
  "the Volkswagen group's portal": {
    api: api.importVWDataAct,
    use: (v) => useImportVWDataAct(v).importExport,
    arg: file,
  },
  TeslaMate: {
    api: api.importTeslaMate,
    use: (v) => useImportTeslaMate(v).importBackup,
    arg: { backup: file },
  },
}

describe('the file imports', () => {
  for (const [name, tt] of Object.entries(imports)) {
    it(`${name}: refreshes the vehicle imported into, not the one shown when it ends`, async () => {
      const shown = ref('first')
      const sent = pending<object>()
      tt.api.mockReturnValue(sent.promise)
      const { result: start, queryClient } = withSetup(() => tt.use(() => shown.value))
      const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
      const done = (start as (arg: unknown) => Promise<unknown>)(tt.arg)
      await flushPromises()
      expect(tt.api.mock.calls[0]?.[0]).toBe('first')
      shown.value = 'second'
      sent.settle({})
      await done
      await flushPromises()
      expectRefreshed(keys(invalidate))
    })
  }
})

// expectRefreshed checks that the first vehicle's imports, trips and maps are read again,
// none of the second's.
function expectRefreshed(refreshed: string[]) {
  for (const of of [importKeys.list, tripKeys.lists, tripKeys.maps]) {
    expect(refreshed).toContain(JSON.stringify(of('first')))
    expect(refreshed).not.toContain(JSON.stringify(of('second')))
  }
}

describe('useDeleteImport', () => {
  it('refreshes the vehicle deleted from, not the one shown when it ends', async () => {
    const shown = ref('first')
    const sent = pending<undefined>()
    api.deleteImport.mockReturnValue(sent.promise)
    const { result, queryClient } = withSetup(() => useDeleteImport(() => shown.value))
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const done = result.deleteImport('aximote')
    await flushPromises()
    expect(api.deleteImport).toHaveBeenCalledWith('first', 'aximote')
    shown.value = 'second'
    sent.settle(undefined)
    await done
    await flushPromises()
    expectRefreshed(keys(invalidate))
  })
})

describe('useStartImport', () => {
  it('keeps the job under the vehicle imported into, not the one shown when it starts', async () => {
    const shown = ref('first')
    const sent = pending<object>()
    api.startAximoteImport.mockReturnValue(sent.promise)
    const { result, queryClient } = withSetup(() => useStartImport(() => shown.value))
    const done = result.startImport({ token: 't', aximoteVehicle: 'a' })
    await flushPromises()
    expect(api.startAximoteImport).toHaveBeenCalledWith('first', 't', 'a')
    shown.value = 'second'
    sent.settle({ id: 'job' })
    await done
    expect(queryClient.getQueryData(importKeys.job('first'))).toEqual({ id: 'job' })
    expect(queryClient.getQueryData(importKeys.job('second'))).toBeUndefined()
  })
})
