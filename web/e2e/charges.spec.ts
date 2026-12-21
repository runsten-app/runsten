import { checkView, exclusive, expect, signIn, tabTo, test, vehicleId } from './support'

test('Urd: the DC charge and its two energies', async ({ page }, testInfo) => {
  await signIn(page)
  test.setTimeout(180_000)
  await exclusive('costs', async () => {
    await page.goto('/')
    await expect(page).toHaveURL(/\/vehicles\/[^/]+$/)
    await page.getByRole('link', { name: 'Charges' }).click()
    await expect(page).toHaveURL(/\/charges$/)

    // The one the collector saw: an imported one is apart (imports.spec.ts).
    const charge = page.locator('.charge-summary').filter({ hasNot: page.locator('.imported') })
    await expect(charge).toHaveCount(1)
    await expect(charge.locator('.figures')).toHaveText(/^DC · \d+\s?% → (79|80)\s?% · /)
    await checkView(page, testInfo, 'charges')

    await charge.click()
    await expect(page).toHaveURL(/\/charges\/[^/?]+$/)
    await page.locator('.energies details:first-of-type summary').click()
    const energies = page.locator('.energies .facts dd')
    await expect(energies).toHaveCount(2)
    for (const energy of await energies.all())
      await expect(energy).toHaveText(/^\d+(\.\d+)?\s?kWh$/)
    await checkView(page, testInfo, 'charge')
  })
})

// Share the place lock with the cost tests: moving the charge while editing
// its total would rightly require confirmation.
test('Charger readings can be saved and removed with the keyboard', async ({ page }, testInfo) => {
  test.setTimeout(180_000)
  await signIn(page)
  await exclusive('costs', async () => {
    const vehicle = await vehicleId(page)
    await page.goto(`/vehicles/${vehicle}/charges`)
    await page
      .locator('.charge-summary')
      .filter({ hasNot: page.locator('.imported') })
      .click()
    await tabTo(page, page.locator('.edit-readings'))
    await page.keyboard.press('Enter')
    const editor = page.locator('.measurements')
    const input = editor.getByLabel('Charger total (kWh)')
    await expect(input).toBeVisible()
    await tabTo(page, input)
    await page.keyboard.type('31,25')
    await page.keyboard.press('Enter')
    await expect(editor.getByText('Manual reading')).toBeVisible()
    await checkView(page, testInfo, 'manual-reading')
    await expect(editor.getByRole('button', { name: 'Use this reading' })).toHaveCount(0)
    const remove = editor.getByRole('button', { name: 'Remove reading' })
    await tabTo(page, remove, 80)
    await page.keyboard.press('Space')
    await expect(remove).toHaveCount(0)
    await expect(input).toHaveValue('')
  })
})
