import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Addresses } from '@/entities/settings'
import { AddressesForm } from '@/features/edit-settings'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import withAddresses from '@fixtures/settings-addresses.json'
import { mountWith } from '@test/utils'

const { setAddresses } = vi.hoisted(() => ({ setAddresses: vi.fn() }))
vi.mock('@/entities/settings', async (original) => ({
  ...(await original<typeof import('@/entities/settings')>()),
  setAddresses,
}))

beforeEach(() => {
  setAddresses.mockReset()
  i18n.global.locale.value = 'en'
})

const on = withAddresses.addresses as Addresses

function form(addresses: Addresses) {
  const m = mountWith(AddressesForm, { props: { addresses } })
  return { ...m, toggle: m.wrapper.findComponent({ name: 'VSwitch' }) }
}

describe('AddressesForm', () => {
  it('says what is sent, and to whom, as the instance names its geocoder', () => {
    const { wrapper, toggle } = form(on)
    expect(wrapper.text()).toContain(
      'rounded to about ten metres, without your account or your vehicle',
    )
    expect(wrapper.text()).toContain('to Nominatim (nominatim.openstreetmap.org)')
    expect(toggle.props('modelValue')).toBe(true)
    expect(toggle.props('label')).toBe('Name positions by their address')
  })

  it('turns them off at once, and says the addresses found are deleted', async () => {
    setAddresses.mockResolvedValue({ ...withAddresses, addresses: { ...on, enabled: false } })
    const { wrapper, toggle } = form(on)
    toggle.vm.$emit('update:modelValue', false)
    await flushPromises()
    expect(setAddresses).toHaveBeenCalledWith(false)
    expect(wrapper.find('[role="status"]').text()).toBe(
      'Addresses turned off: those already found are deleted.',
    )
  })

  it('turns them back on', async () => {
    setAddresses.mockResolvedValue(withAddresses)
    const { wrapper, toggle } = form({ ...on, enabled: false })
    expect(toggle.props('modelValue')).toBe(false)
    toggle.vm.$emit('update:modelValue', true)
    await flushPromises()
    expect(setAddresses).toHaveBeenCalledWith(true)
    expect(wrapper.find('[role="status"]').text()).toBe(
      'Addresses turned on: they appear as they are found.',
    )
  })

  it('tells a failure', async () => {
    setAddresses.mockRejectedValue(new ApiError(500, 'internal', ''))
    const { wrapper, toggle } = form(on)
    toggle.vm.$emit('update:modelValue', false)
    await flushPromises()
    expect(wrapper.find('.v-alert').text()).toBe('The setting could not be saved. Try again later.')
    expect(wrapper.find('[role="status"]').text()).toBe('')
  })
})
