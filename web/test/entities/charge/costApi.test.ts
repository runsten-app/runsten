import { File as NodeFile } from 'node:buffer'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  applyReceiptImport,
  attachOrphanCost,
  chargeKeys,
  deleteChargeCost,
  deleteOrphanCost,
  fetchOrphanCosts,
  previewReceiptImport,
  setChargeCost,
} from '@/entities/charge'
import entered from '@fixtures/charge-cost.json'
import charge from '@fixtures/charge.json'
import orphans from '@fixtures/orphans.json'
import receiptApply from '@fixtures/receipt-apply.json'
import receiptPreview from '@fixtures/receipt-preview.json'
import { apiError, json, stubFetch } from '@test/http'

afterEach(() => vi.unstubAllGlobals())

const vehicle = 'v1'
const path = `/vehicles/${vehicle}/charges/${encodeURIComponent(entered.id)}/cost`
const orphan = orphans.items[0]?.id ?? ''

describe('cost API', () => {
  it('enters the cost of a charge, and gets the charge back', async () => {
    const requests = stubFetch({ [`PUT ${path}`]: () => json(entered) })
    const cost = { amount_minor: 850, energy_kwh: 20.1, note: 'Borne du parking' }
    expect(await setChargeCost(vehicle, entered.id, cost)).toEqual(entered)
    expect(requests[0]?.headers.get('Content-Type')).toBe('application/json')
    expect(await requests[0]?.json()).toEqual(cost)
  })

  it('deletes the entered cost of a charge', async () => {
    const requests = stubFetch({ [`DELETE ${path}`]: () => new Response(null, { status: 204 }) })
    await deleteChargeCost(vehicle, entered.id)
    expect(requests).toHaveLength(1)
  })

  it('lists the orphaned costs, attaches one to a charge, and deletes one', async () => {
    const requests = stubFetch({
      'GET /charge-costs/orphans': () => json(orphans),
      [`PUT /charge-costs/orphans/${orphan}/charge`]: () => json(charge),
      [`DELETE /charge-costs/orphans/${orphan}`]: () => new Response(null, { status: 204 }),
    })
    expect(await fetchOrphanCosts()).toEqual(orphans.items)
    expect(await attachOrphanCost(orphan, vehicle, charge.id)).toEqual(charge)
    expect(await requests[1]?.json()).toEqual({ vehicle, charge: charge.id })
    await deleteOrphanCost(orphan)
    expect(requests).toHaveLength(3)
  })

  it('previews receipt CSV files and applies confirmed items', async () => {
    const requests = stubFetch({
      'POST /charge-costs/receipts/preview': () => json(receiptPreview),
      'POST /charge-costs/receipts/apply': () => json(receiptApply),
    })
    // Vitest cannot read the bytes of a jsdom 31.3 File.
    vi.stubGlobal('File', NodeFile)
    const csv = new File(['billing_period_start,gross_amount,currency_code\n'], 'enbw.csv', {
      type: 'text/csv',
    })
    expect(await previewReceiptImport([csv], 'Europe/Berlin')).toEqual(receiptPreview)
    expect(new URL(requests[0]?.url ?? '').searchParams.get('tz')).toBe('Europe/Berlin')

    const items = [
      {
        vehicle_id: '00000000-0000-0000-0000-000000000002',
        charge_id: '2026-09-28T12:05:00.000000Z',
        amount_minor: 1842,
        energy_kwh: 32.1,
        note: 'EnBW mobility+ — DC fast charge',
        fingerprint: 'fp1',
        replace: false,
      },
    ]
    expect(await applyReceiptImport(items)).toEqual(receiptApply)
    expect(await requests[1]?.json()).toEqual({ items })
  })

  it('fails with the code of the contract', async () => {
    stubFetch({
      [`PUT /charge-costs/orphans/${orphan}/charge`]: () => apiError(409, 'charge_has_cost'),
    })
    await expect(attachOrphanCost(orphan, vehicle, charge.id)).rejects.toMatchObject({
      status: 409,
      code: 'charge_has_cost',
    })
  })

  // Apart from the lists, which the details read as pages; under no prefix of theirs.
  it('keys the orphans and the candidates apart from the lists', () => {
    expect(chargeKeys.orphans()).toEqual(['charge-costs', 'orphans'])
    expect(chargeKeys.candidates(vehicle, 'a', 'b')).toEqual([
      'charge-candidates',
      vehicle,
      'a',
      'b',
    ])
    expect(chargeKeys.candidates(vehicle, 'a', 'b').slice(0, 1)).toEqual(chargeKeys.allCandidates())
  })
})
