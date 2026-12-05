import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { tripKeys } from '@/entities/trip'
import { importKeys, type FileImport } from '@/entities/vehicle-import'
import { ImportSources } from '@/features/manage-imports'
import { ApiError } from '@/shared/api'
import reportFixture from '@fixtures/import-vw-data-act.json'
import { mountWith, testQueryClient } from '@test/utils'

const api = vi.hoisted(() => ({
  fetchImports: vi.fn(),
  fetchImportJob: vi.fn(),
  importVWDataAct: vi.fn(),
}))
vi.mock('@/entities/vehicle-import', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle-import')>()),
  ...api,
}))

const report = reportFixture as FileImport
const exported = new File(['PK'], '20260312054425_WAUZZZGF0TA000001.zip', {
  type: 'application/zip',
})
let wrapper: VueWrapper | undefined

beforeEach(() => {
  for (const f of Object.values(api)) f.mockReset()
  api.fetchImports.mockResolvedValue([])
  api.fetchImportJob.mockResolvedValue(null)
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

async function mounted() {
  const queryClient = testQueryClient()
  const m = mountWith(ImportSources, {
    queryClient,
    props: { vehicle: 'v1', volvo: false, vwGroup: true },
    attachTo: document.body,
  })
  wrapper = m.wrapper
  await flushPromises()
  await m.wrapper.find('.vw-import .toggle').trigger('click')
  await flushPromises()
  return { w: m.wrapper, queryClient }
}

// choose sets the file of the field, as the browser's picker does.
async function choose(w: VueWrapper, file: File) {
  const input = w.find('.vw-import .export input[type="file"]')
  Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
  await input.trigger('change')
}

async function submit(w: VueWrapper) {
  await w.find('.vw-form').trigger('submit')
  await flushPromises()
}

const status = (w: VueWrapper) => w.find('.vw-import [role="status"]').text()
const summary = (w: VueWrapper) => w.findAll('.vw-import .error-summary li').map((li) => li.text())

describe('VWDataActImport', () => {
  it('waits behind a button, which opens the form on its field and gets the focus back', async () => {
    const { w } = await mounted()
    expect(document.activeElement?.id).toBe('vw-export')
    expect(w.find('.vw-import input[type="file"]').attributes('accept')).toBe(
      '.zip,.json,application/zip,application/json',
    )
    await w.find('.vw-form .cancel').trigger('click')
    await flushPromises()
    expect(w.find('.vw-form').exists()).toBe(false)
    const toggle = w.find('.vw-import .toggle')
    expect(toggle.text()).toBe('Choose the export')
    expect(document.activeElement).toBe(toggle.element)
  })

  it('imports the export, shows the report, and reads again what changed', async () => {
    const { w, queryClient } = await mounted()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    expect(w.find('.vw-import a').attributes()).toMatchObject({
      href: 'https://eu-data-act.vwgroup-datahub.com/',
      target: '_blank',
    })
    await choose(w, exported)
    api.importVWDataAct.mockResolvedValue(report)
    await submit(w)
    expect(api.importVWDataAct).toHaveBeenCalledWith('v1', exported)
    expect(status(w)).toBe('Import finished')
    expect(w.find('.vw-form').exists()).toBe(false)
    expect(document.activeElement?.id).toBe('vw-import-toggle')
    const lines = w.findAll('.vw-import .import-report p').map((p) => p.text())
    expect(lines).toEqual([
      '3 charges imported.',
      "One left: it starts after the vehicle's first reading (Monday, 28 September 2026).",
      'One charge left, incomplete or out of bounds.',
    ])
    const keys = invalidate.mock.calls.map(
      ([f]) => (f as { queryKey?: unknown } | undefined)?.queryKey,
    )
    expect(keys).toContainEqual(importKeys.list('v1'))
    expect(keys).toContainEqual(tripKeys.lists('v1'))
  })

  it('keeps the form while the export is sent', async () => {
    const { w } = await mounted()
    await choose(w, exported)
    let finish: (r: FileImport) => void = () => {}
    api.importVWDataAct.mockReturnValue(new Promise<FileImport>((r) => (finish = r)))
    await w.find('.vw-form').trigger('submit')
    await flushPromises()
    expect(w.find('.vw-form .cancel').attributes('disabled')).toBeDefined()
    finish(report)
    await flushPromises()
    expect(w.find('.vw-form').exists()).toBe(false)
  })

  it('asks for the export first', async () => {
    const { w } = await mounted()
    await submit(w)
    expect(api.importVWDataAct).not.toHaveBeenCalled()
    expect(summary(w)).toEqual(["Choose the export's ZIP file."])
    expect(document.activeElement?.classList.contains('error-summary')).toBe(true)
  })

  it.each([
    ['invalid_file', 400, "This is not the portal's export"],
    ['no_history', 400, 'This export holds no charge. The portal often delivers an incomplete'],
    ['no_matching_car', 409, "This export is another car's"],
    ['invalid_body', 400, 'The export is too large'],
    ['network', 0, 'Runsten could not be reached'],
    ['internal', 500, 'The export could not be imported'],
  ] as const)('tells why the export was refused: %s', async (code, httpStatus, text) => {
    const { w } = await mounted()
    await choose(w, exported)
    api.importVWDataAct.mockRejectedValue(new ApiError(httpStatus, code, code))
    await submit(w)
    expect(summary(w)[0]).toContain(text)
    expect(w.find('.vw-import .export').text()).toContain(text)
    expect(w.find('.vw-import .import-report').exists()).toBe(false)
    // Another file clears the error.
    await choose(w, new File(['x'], 'other.zip'))
    await flushPromises()
    expect(summary(w)).toEqual([])
  })

  it('refuses an export larger than the API takes, before sending it', async () => {
    const { w } = await mounted()
    const large = new File(['PK'], 'export.json', { type: 'application/json' })
    Object.defineProperty(large, 'size', { value: 40 * 1024 * 1024 })
    await choose(w, large)
    await submit(w)
    expect(api.importVWDataAct).not.toHaveBeenCalled()
    expect(w.find('.vw-import').text()).toContain('32 MB at most')
  })
})
