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
  const { wrapper: w } = mountWith(ChargerInstallations)
  expect(fetchInstallations).not.toHaveBeenCalled()
  const details = w.get('details')
  details.element.setAttribute('open', '')
  await details.trigger('toggle')
  await flushPromises()
  expect(w.text()).toContain('Garage')
  expect(w.text()).toContain('Home')
  const click = async (label: string) => {
    const button = w.findAll('button').find((b) => b.text() === label)
    if (!button) throw new Error('Missing button ' + label)
    await button.trigger('click')
    await flushPromises()
  }
  await click('New code')
  expect(changeInstallation).not.toHaveBeenCalled()
  await click('New code')
  expect(changeInstallation).toHaveBeenCalledWith({ action: 'rotate', id: 'one' })
  expect(w.get('textarea').element.value).toBe('here.one.setup')
  details.element.removeAttribute('open')
  await details.trigger('toggle')
  expect(w.find('textarea').exists()).toBe(false)
  details.element.setAttribute('open', '')
  await details.trigger('toggle')
  await click('Disconnect')
  await click('Disconnect')
  expect(changeInstallation).toHaveBeenLastCalledWith({ action: 'revoke', id: 'one' })
  expect(w.find('textarea').exists()).toBe(false)
})
