import { flushPromises } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { ChargerInstallations } from '@/features/manage-measurements'
import { mountWith } from '@test/utils'
const { fetchInstallations, changeInstallation } = vi.hoisted(() => ({
  fetchInstallations: vi.fn(),
  changeInstallation: vi.fn(),
}))
vi.mock('@/entities/charge', async (original) => ({
  ...(await original<typeof import('@/entities/charge')>()),
  fetchInstallations,
  changeInstallation,
}))
vi.mock('@/entities/place', async (original) => ({
  ...(await original<typeof import('@/entities/place')>()),
  fetchPlaces: async () => [{ id: 'here', name: 'Home' }],
}))
it('confirms replacement, hides the code on close and disconnects without exposing a secret', async () => {
  fetchInstallations.mockResolvedValue([
    { id: 'one', name: 'Garage', source: 'ha', place: 'here', status: 'paired' },
  ])
  changeInstallation
    .mockResolvedValueOnce({ code: 'here.one.setup' })
    .mockResolvedValueOnce({ code: '' })
  const { wrapper: w } = mountWith(ChargerInstallations, { attachTo: document.body })
  expect(fetchInstallations).not.toHaveBeenCalled()
  const details = w.get('details')
  details.element.setAttribute('open', '')
  await details.trigger('toggle')
  await flushPromises()
  expect(w.text()).toContain('Garage')
  expect(w.text()).toContain('No sessions received yet')
  expect(w.text()).toContain('Home')
  const click = async (label: string) => {
    const button = w.findAll('button').find((b) => b.text() === label)
    if (!button) throw new Error('Missing button ' + label)
    await button.trigger('click')
    await flushPromises()
  }
  const status = w.get('[role="status"]')
  const confirm = async (label: string) => {
    const dialog = document.querySelector(
      '[role="dialog"][aria-labelledby*="' + (label === 'Disconnect' ? 'revoke' : 'rotate') + '"]',
    )
    if (!dialog) throw new Error('Missing dialog ' + label)
    const button = Array.from(dialog.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === label,
    )
    if (!button) throw new Error('Missing confirmation ' + label)
    button.click()
    await flushPromises()
  }
  await click('New code')
  expect(changeInstallation).not.toHaveBeenCalled()
  await confirm('New code')
  expect(document.activeElement).toBe(w.get('textarea').element)
  expect(status.text()).toBe('Pairing code ready.')
  expect(changeInstallation).toHaveBeenCalledWith({ action: 'rotate', id: 'one' })
  expect(w.get('textarea').element.value).toBe('here.one.setup')
  details.element.removeAttribute('open')
  await details.trigger('toggle')
  expect(w.find('textarea').exists()).toBe(false)
  details.element.setAttribute('open', '')
  await details.trigger('toggle')
  await click('Disconnect')
  fetchInstallations.mockResolvedValue([
    { id: 'one', name: 'Garage', source: 'ha', place: 'here', status: 'inactive' },
  ])
  await confirm('Disconnect')
  expect(document.activeElement).toBe(w.get('#charger-new-one').element)
  expect(w.get('#charger-new-one').text()).toBe('New code')
  expect(w.get('#charger-new-one').attributes('disabled')).toBeUndefined()
  expect(w.findAll('section button')).toHaveLength(3)
  expect(status.text()).toBe('Installation disconnected.')
  expect(changeInstallation).toHaveBeenLastCalledWith({ action: 'revoke', id: 'one' })
  expect(w.find('textarea').exists()).toBe(false)
  changeInstallation.mockRejectedValueOnce(new Error('offline'))
  await click('New code')
  await confirm('New code')
  expect(document.activeElement).toBe(w.get('.error-summary').element)
  w.unmount()
})
it('focuses the summary on submission and clears the source error as it is corrected', async () => {
  fetchInstallations.mockResolvedValue([])
  changeInstallation.mockClear()
  const { wrapper: w } = mountWith(ChargerInstallations, { attachTo: document.body })
  const details = w.get('details')
  details.element.setAttribute('open', '')
  await details.trigger('toggle')
  await flushPromises()
  const source = w.get('#charger-source')
  await source.setValue('wallbox.v1')
  expect(w.find('.error-summary').exists()).toBe(false)
  await w.get('form').trigger('submit')
  await flushPromises()
  expect(document.activeElement).toBe(w.get('.error-summary').element)
  expect(source.attributes('aria-invalid')).toBe('true')
  expect(w.get('a[href="#charger-source"]').text()).toContain('1–64')
  await source.setValue('wallbox_v1')
  expect(w.find('a[href="#charger-source"]').exists()).toBe(false)
  expect(changeInstallation).not.toHaveBeenCalled()
  w.unmount()
})

it('renames and removes the selected charger while keeping a same-model peer', async () => {
  const garage = {
    id: 'one',
    name: 'Zappi garage',
    source: 'ha',
    place: 'here',
    status: 'paired',
    received: true,
  }
  const other = { ...garage, id: 'two', name: 'Zappi drive', received: false }
  fetchInstallations.mockResolvedValue([garage, other])
  changeInstallation
    .mockResolvedValueOnce({ code: 'here.one.setup' })
    .mockResolvedValue({ code: '' })
  const { wrapper: w } = mountWith(ChargerInstallations, { attachTo: document.body })
  const details = w.get('details')
  details.element.setAttribute('open', '')
  await details.trigger('toggle')
  await flushPromises()
  expect(w.text()).toContain('Session received')
  for (const action of ['New code', 'Rename', 'Remove']) {
    const activator = w
      .get('section')
      .findAll('button')
      .find((b) => b.text() === action)
    if (!activator) throw new Error('Missing ' + action)
    await activator.trigger('click')
    await flushPromises()
    const operation = action === 'New code' ? 'rotate' : action.toLowerCase()
    const dialog = document.querySelector(
      `[role="dialog"][aria-labelledby="charger-${operation}-one"]`,
    )
    if (!dialog) throw new Error('Missing dialog')
    if (action === 'Rename') {
      const input = dialog.querySelector('input')
      if (!input) throw new Error('Missing name field')
      expect(input.value).toBe(garage.name)
      input.value = 'West'
      input.dispatchEvent(new Event('input', { bubbles: true }))
      await flushPromises()
      fetchInstallations.mockResolvedValue([{ ...garage, name: 'West' }, other])
    } else if (action === 'Remove') fetchInstallations.mockResolvedValue([other])
    const confirmButton = Array.from(dialog.querySelectorAll('button')).find(
      (b) => b.textContent?.trim() === action,
    )
    if (!confirmButton) throw new Error('Missing confirmation')
    confirmButton.click()
    await flushPromises()
    expect(changeInstallation).toHaveBeenLastCalledWith({
      action: operation,
      id: 'one',
      ...(action === 'Rename' ? { name: 'West' } : {}),
    })
    if (action === 'Rename')
      expect(w.get<HTMLTextAreaElement>('#charger-code').element.value).toBe('here.one.setup')
    expect(w.text()).toContain(other.name)
  }
  expect(w.findAll('section')).toHaveLength(1)
  w.unmount()
})
