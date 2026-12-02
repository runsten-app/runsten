import type { Page } from '@playwright/test'
import { checkView, expect, signIn, test } from './support'

type Stored = { id: string; description: string }

// mine are the account's webhooks a project made, by its note: the four projects run at
// once against one account, each with its own.
async function mine(page: Page, note: string): Promise<Stored[]> {
  const list = await page.request.get('/api/v1/webhooks')
  expect(list.status(), 'GET /webhooks').toBe(200)
  return ((await list.json()).items as Stored[]).filter((w) => w.description === note)
}

async function removeMine(page: Page, note: string) {
  for (const w of await mine(page, note)) {
    expect((await page.request.delete(`/api/v1/webhooks/${w.id}`)).status()).toBe(204)
  }
}

// An address is added in the settings, its secret shown once, then it is tested, paused
// and enabled again, its secret replaced, and removed. Nothing listens at the address:
// the outcome of the deliveries is not checked, only that they are listed.
test('Settings: a webhook is added, tested, changed, its secret replaced, and removed', async ({
  page,
}, testInfo) => {
  const note = `E2E ${testInfo.project.name}`
  await signIn(page)
  await removeMine(page, note)
  try {
    await page.goto('/settings/integrations')
    const section = page.getByRole('region', { name: 'Webhooks', exact: true })
    await section.getByRole('button', { name: 'Add a webhook' }).click()
    await expect(section.getByLabel('Address', { exact: true })).toBeFocused()

    // A wrong address: told before sending, in a summary that leads to the field.
    await section.getByLabel('Address', { exact: true }).fill('n8n.example.invalid/webhook')
    await section.getByRole('button', { name: 'Add the webhook' }).click()
    const summary = section.locator('.error-summary')
    await expect(summary).toBeFocused()
    await expect(summary).toContainText('Address: The address starts with http:// or https://.')
    await checkView(page, testInfo, 'webhook-errors')
    await summary.getByRole('link').click()
    await expect(section.getByLabel('Address', { exact: true })).toBeFocused()

    await section
      .getByLabel('Address', { exact: true })
      .fill('https://n8n.example.invalid/webhook/runsten')
    await section.getByLabel('Description', { exact: true }).fill(note)
    await section.getByRole('button', { name: 'Add the webhook' }).click()
    const secretField = section.getByLabel('Signing secret')
    await expect(secretField).toBeFocused()
    const secret = await secretField.inputValue()
    expect(secret).toMatch(/^whsec_[A-Za-z0-9+/]+=*$/)
    await expect(section.getByRole('link', { name: /How to check a signature/ })).toHaveAttribute(
      'href',
      'https://runsten.app/docs/guide/webhooks',
    )
    await checkView(page, testInfo, 'webhook-created')
    await section.getByRole('button', { name: 'I have copied it' }).click()
    const row = section.locator('.hook', { hasText: note })
    await expect(row.locator('.host')).toHaveText('n8n.example.invalid')
    await expect(row).toContainText('Trip completed, Charge completed')
    await expect(row.locator('.state')).toHaveText('Active')
    await expect(section).not.toContainText(secret)
    expect(await mine(page, note)).toHaveLength(1)
    expect(JSON.stringify(await (await page.request.get('/api/v1/webhooks')).json())).not.toContain(
      secret,
    )

    // A test event: queued, and listed with the deliveries.
    await row.getByRole('button', { name: `Send a test event to ${note}` }).click()
    await expect(section.getByRole('status')).toContainText(`Test event queued for ${note}`)
    await expect(row.locator('.delivery').first()).toContainText('Test')
    await expect(row.getByRole('button', { name: 'Latest deliveries' })).toHaveAttribute(
      'aria-expanded',
      'true',
    )
    await checkView(page, testInfo, 'webhook-deliveries')

    // Paused: no test is offered for it, and it says so.
    await row.getByRole('button', { name: `Edit the webhook ${note}` }).click()
    await expect(section.getByLabel('Address', { exact: true })).toBeFocused()
    await checkView(page, testInfo, 'webhook-edit')
    await section.getByLabel('Send the events to this address').uncheck()
    await section.getByLabel('Charge completed').uncheck()
    await section.getByRole('button', { name: 'Save the webhook' }).click()
    await expect(section.getByRole('status')).toHaveText('Webhook saved.')
    await expect(row.locator('.state')).toContainText('Paused by you')
    await expect(row.locator('.events')).toHaveText('Trip completed')
    await expect(row.getByRole('button', { name: /^Send a test event/ })).toHaveCount(0)
    expect((await mine(page, note))[0]).toMatchObject({
      enabled: false,
      disabled_reason: 'user',
      events: ['trip.completed'],
    })

    // Enabled again, from the same form.
    await row.getByRole('button', { name: `Edit the webhook ${note}` }).click()
    await section.getByLabel('Send the events to this address').check()
    await section.getByRole('button', { name: 'Save the webhook' }).click()
    await expect(section.getByRole('status')).toHaveText('Webhook saved.')
    await expect(row.locator('.state')).toHaveText('Active')

    // A new secret: the old one still signs for a day.
    await row.getByRole('button', { name: `Replace the secret of ${note}` }).click()
    const dialog = page.getByRole('dialog')
    await checkView(page, testInfo, 'webhook-rotate')
    await dialog.getByRole('button', { name: 'Replace' }).click()
    await expect(section.getByLabel('Signing secret')).toBeFocused()
    expect(await section.getByLabel('Signing secret').inputValue()).toMatch(/^whsec_/)
    expect(await section.getByLabel('Signing secret').inputValue()).not.toBe(secret)
    await expect(row.locator('.overlap')).toContainText('still signs the deliveries until')
    await section.getByRole('button', { name: 'I have copied it' }).click()

    await row.getByRole('button', { name: `Remove the webhook ${note}` }).click()
    await checkView(page, testInfo, 'webhook-remove')
    await dialog.getByRole('button', { name: 'Remove' }).click()
    await expect(section.getByRole('status')).toHaveText(`Webhook ${note} removed.`)
    await expect(row).toHaveCount(0)
    expect(await mine(page, note)).toEqual([])
  } finally {
    await removeMine(page, note)
  }
})
