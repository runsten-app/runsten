import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import type { Settings } from '@/entities/settings'
import { FuelEstimatesForm } from '@/features/edit-settings'
import { ApiError } from '@/shared/api'
import { i18n } from '@/shared/i18n'
import settings from '@fixtures/settings.json'
import { mountWith, testQueryClient } from '@test/utils'

const { setFuelEstimates } = vi.hoisted(() => ({ setFuelEstimates: vi.fn() }))
vi.mock('@/entities/settings', async (original) => ({
  ...(await original<typeof import('@/entities/settings')>()),
  setFuelEstimates,
}))

const off = settings as Settings
const on = (default_country: 'SE' | null = null): Settings => ({
  ...off,
  fuel_estimates: { ...off.fuel_estimates, enabled: true, default_country },
})

beforeEach(() => {
  setFuelEstimates.mockReset()
  i18n.global.locale.value = 'en'
})

function form(s: Settings, queryClient = testQueryClient()) {
  return mountWith(FuelEstimatesForm, {
    queryClient,
    props: { settings: s },
    attachTo: document.body,
  })
}
type Wrapper = ReturnType<typeof form>['wrapper']
const select = (w: Wrapper) => w.findComponent({ name: 'VSelect' })
const turn = (w: Wrapper, value: boolean) =>
  w.find<HTMLInputElement>('#settings-fuel-estimates').setValue(value)
const submit = async (w: Wrapper) => {
  await w.find('form').trigger('submit')
  await flushPromises()
}

describe('FuelEstimatesForm', () => {
  it('is off until asked, says what is estimated, and credits the prices', () => {
    const { wrapper } = form(off)
    expect(wrapper.find<HTMLInputElement>('#settings-fuel-estimates').element.checked).toBe(false)
    expect(select(wrapper).exists()).toBe(false)
    expect(wrapper.find('.help').text()).toContain('sends nothing about your car')
    expect(wrapper.find('.unsupported').exists()).toBe(false)
    const credits = wrapper.find('.fuel-price-credits')
    expect(credits.text().replace(/\s+/g, ' ')).toBe(
      "Runsten's estimates, from average prices: European Commission, Weekly Oil Bulletin (CC BY 4.0)",
    )
    expect(credits.findAll('a').map((a) => a.attributes('href'))).toEqual([
      'https://energy.ec.europa.eu/data-and-analysis/weekly-oil-bulletin_en',
      'https://creativecommons.org/licenses/by/4.0/',
    ])
    wrapper.unmount()
  })

  it('offers the countries by name, sorted in the language, once on', async () => {
    i18n.global.locale.value = 'sv'
    const { wrapper } = form(off)
    await turn(wrapper, true)
    const [none, ...items] = select(wrapper).props('items') as { value: string; title: string }[]
    expect(none).toEqual({ value: '', title: 'Inget' })
    expect(select(wrapper).props('modelValue')).toBe('')
    expect(items).toHaveLength(off.fuel_estimates.countries.length)
    const titles = items.map((i) => i.title)
    expect(titles).toEqual([...titles].sort(new Intl.Collator('sv').compare))
    // Österrike comes last in Swedish.
    expect(items.at(-1)).toEqual({ value: 'AT', title: 'Österrike' })
    wrapper.unmount()
  })

  it('saves it with the country, refreshes what holds estimates, and says so', async () => {
    setFuelEstimates.mockResolvedValue(on('SE'))
    const queryClient = testQueryClient()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const { wrapper } = form(off, queryClient)
    await turn(wrapper, true)
    select(wrapper).vm.$emit('update:modelValue', 'SE')
    await submit(wrapper)
    expect(setFuelEstimates).toHaveBeenCalledWith({ enabled: true, default_country: 'SE' })
    expect(wrapper.find('[role="status"]').text()).toBe('Setting saved.')
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['refuels'] })
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['stats'] })
    wrapper.unmount()
  })

  it('keeps the confirmation when the server clears the country, until the next edit', async () => {
    setFuelEstimates.mockResolvedValue(off)
    const props = reactive({ settings: on('SE') })
    const { wrapper } = mountWith(FuelEstimatesForm, { props })
    await turn(wrapper, false)
    await submit(wrapper)
    props.settings = off
    await flushPromises()
    expect(wrapper.get('.status').text()).toBe('Setting saved.')
    await turn(wrapper, true)
    expect(wrapper.get('.status').text()).toBe('')
    expect(select(wrapper).props('modelValue')).toBe('')
    wrapper.unmount()
  })

  it('takes the country back, and sends none once off', async () => {
    setFuelEstimates.mockResolvedValue(on())
    const { wrapper } = form(on('SE'))
    expect(select(wrapper).props('modelValue')).toBe('SE')
    select(wrapper).vm.$emit('update:modelValue', '')
    await submit(wrapper)
    expect(setFuelEstimates).toHaveBeenLastCalledWith({ enabled: true, default_country: null })
    select(wrapper).vm.$emit('update:modelValue', 'SE')
    await turn(wrapper, false)
    await submit(wrapper)
    expect(setFuelEstimates).toHaveBeenLastCalledWith({ enabled: false, default_country: null })
    wrapper.unmount()
  })

  it('says no estimate exists in a currency the prices are not known in', () => {
    const { wrapper } = form({ ...off, currency: { code: 'USD', minor_digits: 2 } })
    expect(wrapper.find('.unsupported').text()).toBe(
      'No estimate exists in US Dollar, the currency of your account.',
    )
    wrapper.unmount()
  })

  it.each([
    [new ApiError(0, 'network', ''), 'Runsten cannot be reached. Try again in a moment.'],
    [new ApiError(500, 'internal', ''), 'The setting could not be saved. Try again later.'],
  ])('explains %o, until changed again', async (error, text) => {
    setFuelEstimates.mockRejectedValue(error)
    const { wrapper } = form(off)
    await turn(wrapper, true)
    await submit(wrapper)
    expect(wrapper.get('.error-summary li').text()).toBe(text)
    expect(document.activeElement).toBe(wrapper.get('.error-summary').element)
    expect(wrapper.find('[role="status"]').text()).toBe('')
    await turn(wrapper, false)
    expect(wrapper.find('.v-alert').exists()).toBe(false)
    wrapper.unmount()
  })

  it('takes no change while it saves, and still tells a failure', async () => {
    let refuse: (e: ApiError) => void = () => {}
    setFuelEstimates.mockReturnValue(new Promise((_, reject) => (refuse = reject)))
    const { wrapper } = form(on('SE'))
    await submit(wrapper)
    await turn(wrapper, false)
    expect(wrapper.find<HTMLInputElement>('#settings-fuel-estimates').element.checked).toBe(true)
    expect(select(wrapper).props('readonly')).toBe(true)
    await submit(wrapper)
    expect(setFuelEstimates).toHaveBeenCalledTimes(1)
    refuse(new ApiError(500, 'internal', ''))
    await flushPromises()
    expect(wrapper.find('.v-alert').exists()).toBe(true)
    await turn(wrapper, false)
    expect(select(wrapper).exists()).toBe(false)
    wrapper.unmount()
  })

  it('follows the settings once they change', async () => {
    const props = reactive({ settings: off })
    const { wrapper } = mountWith(FuelEstimatesForm, { props })
    props.settings = on('SE')
    await flushPromises()
    expect(select(wrapper).props('modelValue')).toBe('SE')
  })
})
