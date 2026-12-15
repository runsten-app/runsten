import type { Page } from '@playwright/test'
import { checkView, expect, signIn, test } from './support'

// reading is a value of the state, by its label.
const reading = (page: Page, label: string) =>
  page.locator('.reading').filter({ has: page.getByText(label, { exact: true }) })

test('Verdandi: the state of charge, the range and how fresh they are', async ({
  page,
}, testInfo) => {
  await signIn(page)
  await page.goto('/')
  await expect(page).toHaveURL(/\/vehicles\/[^/]+$/)
  // The scenario's family is not in the catalog: the family large, the year under it.
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('EX-SIM')
  await expect(page.locator('.stage-title .model')).toHaveText('2026')

  const soc = reading(page, 'State of charge')
  await expect(soc.locator('.value')).toHaveText(/^\d+(\.\d+)?\s?%$/)
  // The headline says when the values were checked: the battery's tile never repeats it.
  await expect(page.locator('.battery .under-bar')).not.toContainText('checked')
  await expect(reading(page, 'Range').locator('.value')).toHaveText(/^\d[\d,]*\s?km$/)
  // The charge, one line under the battery's bar, or its own tile while one runs.
  await expect(page.getByRole('heading', { name: 'Charging', exact: true })).toBeVisible()
  await expect(reading(page, 'Odometer').locator('.value')).toHaveText(/^\d[\d,]*\s?km$/)
  await expect(page.getByText(/^Last checked (now|.+ ago)$/)).toBeVisible()
  await expect(page.getByRole('link', { name: 'State' })).toHaveAttribute('aria-current', 'page')
  await checkView(page, testInfo, 'state')
})
