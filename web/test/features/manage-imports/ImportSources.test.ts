import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ImportSources } from '@/features/manage-imports'
import { mountWith } from '@test/utils'

const api = vi.hoisted(() => ({ fetchImportJob: vi.fn() }))
vi.mock('@/entities/vehicle-import', async (original) => ({
  ...(await original<typeof import('@/entities/vehicle-import')>()),
  ...api,
}))

let wrapper: VueWrapper | undefined
beforeEach(() => {
  api.fetchImportJob.mockReset()
  api.fetchImportJob.mockResolvedValue(null)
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
