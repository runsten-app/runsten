import { flushPromises } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { rankingsShown } from '@/features/compare-vehicles'
import { PreferencesPage } from '@/pages/preferences'
import { i18n } from '@/shared/i18n'
import { withMapTiles, withoutMapTiles } from '@test/mapMeta'
import { mountWith } from '@test/utils'

afterEach(() => {
  i18n.global.locale.value = 'en'
  withoutMapTiles()
})

describe('PreferencesPage', () => {
  it('chooses the language, under its heading', async () => {
    const { wrapper } = mountWith(PreferencesPage)
    await flushPromises()
    expect(wrapper.find('.v-main h1').text()).toBe('Preferences')
    expect(wrapper.find('.v-main h2').text()).toBe('Language')
    wrapper.findComponent({ name: 'VSelect' }).vm.$emit('update:modelValue', 'fr')
    expect(i18n.global.locale.value).toBe('fr')
  })

  it('remembers the Garage ranking preference in this browser', async () => {
    const { wrapper } = mountWith(PreferencesPage)
    const checkbox = wrapper.get<HTMLInputElement>('.garage-rankings input')
    expect(checkbox.element.checked).toBe(true)
    await checkbox.setValue(false)
    expect(localStorage.getItem('runsten.garage.rankings')).toBe('off')
    await checkbox.setValue(true)
    expect(localStorage.getItem('runsten.garage.rankings')).toBe('on')
  })

  it('keeps the saved ranking preference when storage is full', async () => {
    const { wrapper } = mountWith(PreferencesPage)
    const checkbox = wrapper.get<HTMLInputElement>('.garage-rankings input')
    using write = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('Full', 'QuotaExceededError')
    })
    await checkbox.setValue(false)
    expect(write).toHaveBeenCalledWith('runsten.garage.rankings', 'off')
    expect(rankingsShown.value).toBe(true)
    expect(checkbox.element.checked).toBe(true)
  })

  it('offers the clock', async () => {
    const { wrapper } = mountWith(PreferencesPage)
    await flushPromises()
    expect(wrapper.find('#preferences-clock-title').text()).toBe('Clock')
    expect(wrapper.find('.clock-toggle').exists()).toBe(true)
  })

  it('offers to hide the maps only where the instance has them', async () => {
    const without = mountWith(PreferencesPage).wrapper
    await flushPromises()
    expect(without.find('.maps-toggle').exists()).toBe(false)
    withMapTiles()
    const w = mountWith(PreferencesPage).wrapper
    await flushPromises()
    expect(w.find('#preferences-maps-title').text()).toBe('Maps')
    expect(w.find('.maps-toggle').exists()).toBe(true)
  })
})
