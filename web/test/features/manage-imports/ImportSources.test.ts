import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import type { AximoteVehicle, ImportJob } from '@/entities/vehicle-import'
import { ImportSources } from '@/features/manage-imports'
import { ApiError } from '@/shared/api'
import vehiclesFixture from '@fixtures/aximote-vehicles.json'
import pendingFixture from '@fixtures/import-job-pending.json'
import aaosFixture from '@fixtures/import-aaos-logging.json'
import teslamateFixture from '@fixtures/import-teslamate.json'
import portalFixture from '@fixtures/import-volvo-data-portal.json'
import vwFixture from '@fixtures/import-vw-data-act.json'
import settingsFixture from '@fixtures/settings.json'
import { mountWith } from '@test/utils'

const api = vi.hoisted(() => ({
  fetchImportJob: vi.fn(),
  fetchAximoteVehicles: vi.fn(),
  startAximoteImport: vi.fn(),
  importTeslaMate: vi.fn(),
  importVolvoDataPortal: vi.fn(),
  importAAOSLogging: vi.fn(),
  importVWDataAct: vi.fn(),
}))
vi.mock('@/entities/vehicle-import', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle-import')>()),
  ...api,
}))
const settings = vi.hoisted(() => ({ fetchSettings: vi.fn() }))
vi.mock('@/entities/settings', async (original) => ({
  ...(await original<typeof import('@/entities/settings')>()),
  ...settings,
}))

let wrapper: VueWrapper | undefined
beforeEach(() => {
  for (const f of [...Object.values(api), settings.fetchSettings]) f.mockReset()
  api.fetchImportJob.mockResolvedValue(null)
  settings.fetchSettings.mockResolvedValue(settingsFixture)
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
})

async function mounted(volvo: boolean, tesla = false, vwGroup = false) {
  wrapper = mountWith(ImportSources, {
    props: { vehicle: 'v1', volvo, tesla, aaos: !tesla, vwGroup },
  }).wrapper
  await flushPromises()
  return wrapper
}

describe('ImportSources', () => {
  it("offers Aximote, the Volvo Data Portal and AAOS Logging under one heading, the files' forms behind a button", async () => {
    const w = await mounted(true)
    expect(w.find('h3').text()).toBe('Add history')
    expect(w.findAll('h4').map((h) => h.text())).toEqual([
      'Import from Aximote Beta',
      'Import from the Volvo Data Portal Beta',
      'Import from AAOS Logging Beta',
    ])
    // Before a first import, Aximote's form is open; the files' wait.
    expect(w.find('.import-form').exists()).toBe(true)
    expect(w.find('.portal-form').exists()).toBe(false)
    expect(w.find('.aaos-form').exists()).toBe(false)
  })

  it('offers no portal to a vehicle that is not a Volvo', async () => {
    const w = await mounted(false)
    expect(w.findAll('h4').map((h) => h.text())).toEqual([
      'Import from Aximote Beta',
      'Import from AAOS Logging Beta',
    ])
    expect(w.find('.portal-import').exists()).toBe(false)
  })

  it("offers the export of the Volkswagen group's portal to a car of the group, last", async () => {
    const w = await mounted(false, false, true)
    expect(w.findAll('h4').map((h) => h.text())).toEqual([
      'Import from Aximote Beta',
      'Import from AAOS Logging Beta',
      "Import from the Volkswagen group's data portal Beta",
    ])
    expect(w.find('.vw-form').exists()).toBe(false)
  })

  it('offers TeslaMate first to a Tesla', async () => {
    const w = await mounted(false, true)
    expect(w.findAll('h4').map((h) => h.text())).toEqual([
      'Import from TeslaMate Beta',
      'Import from Aximote Beta',
    ])
  })
})

// pending is a promise the test settles once another vehicle is shown.
function pending<T>() {
  let settle: (v: T) => void = () => {}
  let refuse: (e: unknown) => void = () => {}
  const promise = new Promise<T>((resolve, reject) => {
    settle = resolve
    refuse = reject
  })
  return { promise, settle, refuse }
}

const file = new File(['{}'], 'export.zip')

// choose sets a file input's files, as the browser's picker does.
async function choose(w: VueWrapper, selector: string) {
  const input = w.find(selector)
  Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
  await input.trigger('change')
  await flushPromises()
}

// Each file import, sent into the first vehicle while its page is shown, ends once the
// page shows the second one.
const sources = [
  {
    name: 'TeslaMate',
    props: { volvo: false, tesla: true },
    api: api.importTeslaMate,
    report: teslamateFixture,
    send: async (w: VueWrapper) => {
      await w.find('.teslamate-import .toggle').trigger('click')
      await flushPromises()
      await choose(w, '.teslamate-import .backup input[type="file"]')
      await w.find('.teslamate-form').trigger('submit')
    },
  },
  {
    name: 'the Volvo Data Portal',
    props: { volvo: true },
    api: api.importVolvoDataPortal,
    report: portalFixture,
    send: (w: VueWrapper) => choose(w, '.portal-import input.picker'),
  },
  {
    name: 'AAOS Logging',
    props: { volvo: false },
    api: api.importAAOSLogging,
    report: aaosFixture,
    send: async (w: VueWrapper) => {
      await w.find('.aaos-import .toggle').trigger('click')
      await flushPromises()
      await choose(w, '.aaos-import .export input[type="file"]')
      await w.find('.aaos-form').trigger('submit')
    },
  },
  {
    name: "the Volkswagen group's portal",
    props: { volvo: false, vwGroup: true },
    api: api.importVWDataAct,
    report: vwFixture,
    send: async (w: VueWrapper) => {
      await w.find('.vw-import .toggle').trigger('click')
      await flushPromises()
      await choose(w, '.vw-import .export input[type="file"]')
      await w.find('.vw-form').trigger('submit')
    },
  },
]

// sentThenSwitched sends an import into the first vehicle, then shows the second.
async function sentThenSwitched(source: (typeof sources)[number]) {
  const sent = pending<object>()
  source.api.mockReturnValue(sent.promise)
  const props = reactive({ vehicle: 'v1', ...source.props })
  wrapper = mountWith(ImportSources, { props, attachTo: document.body }).wrapper
  await flushPromises()
  await source.send(wrapper)
  await flushPromises()
  expect(source.api.mock.calls[0]?.[0]).toBe('v1')
  props.vehicle = 'v2'
  await flushPromises()
  ;(document.activeElement as HTMLElement | null)?.blur()
  return { w: wrapper, sent, props }
}

// expectNothingOf checks the second vehicle's page tells nothing of the first's import:
// no report, no error, no status, nothing pending, and the focus left where it was.
function expectNothingOf(w: VueWrapper) {
  expect(w.find('.import-report').exists()).toBe(false)
  expect(w.find('.import-error').exists()).toBe(false)
  expect(w.find('.error-summary').exists()).toBe(false)
  expect(w.find('[aria-invalid="true"]').exists()).toBe(false)
  expect(w.findAll('[role="status"]').map((s) => s.text())).toEqual(
    w.findAll('[role="status"]').map(() => ''),
  )
  expect(w.find('.v-btn--loading').exists()).toBe(false)
  expect(document.activeElement).toBe(document.body)
}

describe('an import while another vehicle is shown', () => {
  for (const source of sources) {
    it(`${source.name}: its report does not show on the second vehicle`, async () => {
      const { w, sent } = await sentThenSwitched(source)
      expectNothingOf(w)
      sent.settle(source.report)
      await flushPromises()
      expectNothingOf(w)
    })

    it(`${source.name}: its error does not show on the second vehicle`, async () => {
      const { w, sent } = await sentThenSwitched(source)
      sent.refuse(new ApiError(500, 'internal', 'internal'))
      await flushPromises()
      expectNothingOf(w)
    })
  }

  for (const source of sources) {
    it(`${source.name}: coming back finds it pending, then its report`, async () => {
      const { w, sent, props } = await sentThenSwitched(source)
      props.vehicle = 'v1'
      await flushPromises()
      expect(w.find('.v-btn--loading').exists()).toBe(true)
      sent.settle(source.report)
      await flushPromises()
      expect(w.find('.import-report').exists()).toBe(true)
      expect(source.api).toHaveBeenCalledTimes(1)
    })

    it(`${source.name}: coming back after it failed finds its error`, async () => {
      const { w, sent, props } = await sentThenSwitched(source)
      sent.refuse(new ApiError(500, 'internal', 'internal'))
      await flushPromises()
      props.vehicle = 'v1'
      await flushPromises()
      expect(w.find('.error-summary, .import-error').exists()).toBe(true)
      expect(w.find('.import-report').exists()).toBe(false)
    })
  }

  it("Aximote: the start of the first vehicle's import does not show on the second", async () => {
    api.fetchAximoteVehicles.mockResolvedValue(vehiclesFixture.items as AximoteVehicle[])
    const started = pending<ImportJob>()
    api.startAximoteImport.mockReturnValue(started.promise)
    const props = reactive({ vehicle: 'v1', volvo: false })
    wrapper = mountWith(ImportSources, { props, attachTo: document.body }).wrapper
    const w = wrapper
    await flushPromises()
    await w.find('#aximote-token').setValue('axm_pat_AAAAAAAAAAAAAAAAAAAAAAAAAA')
    await w.find('.import-form').trigger('submit')
    await flushPromises()
    await w.find('.import-form').trigger('submit')
    await flushPromises()
    expect(api.startAximoteImport.mock.calls[0]?.[0]).toBe('v1')

    props.vehicle = 'v2'
    await flushPromises()
    started.settle(pendingFixture.job as ImportJob)
    await flushPromises()
    // The second vehicle's form, empty: neither the token, the vehicles listed, nor the
    // first's start.
    expect(w.find<HTMLInputElement>('#aximote-token').element.value).toBe('')
    expect(w.find('.vehicle').exists()).toBe(false)
    expect(w.find('.import-progress').exists()).toBe(false)
    expect(w.find('.aximote-import [role="status"]').text()).toBe('')
  })
})
