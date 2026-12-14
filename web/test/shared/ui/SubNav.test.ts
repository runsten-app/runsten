import { flushPromises } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { SubNav } from '@/shared/ui'
import { mountWith, testRouter } from '@test/utils'

const items = [
  { to: '/settings', label: 'General' },
  { to: '/preferences', label: 'Preferences' },
]

describe('SubNav', () => {
  it('is a labelled nav of links, the page shown marked as current', async () => {
    const router = testRouter()
    await router.push('/preferences')
    const { wrapper } = mountWith(SubNav, { router, props: { label: 'Areas', items } })
    await flushPromises()
    const nav = wrapper.find('nav')
    expect(nav.attributes('aria-label')).toBe('Areas')
    expect(nav.find('[role="tablist"]').exists()).toBe(false)
    const links = nav.findAll('li > a')
    expect(links.map((a) => a.text())).toEqual(['General', 'Preferences'])
    expect(links.map((a) => a.attributes('aria-current'))).toEqual([undefined, 'page'])
  })
  it("puts a dot after an item's label, read with it", async () => {
    const { wrapper } = mountWith(SubNav, {
      router: testRouter(),
      props: { label: 'Areas', items: [items[0], { ...items[1], attention: 'Look here' }] },
    })
    await flushPromises()
    const links = wrapper.findAll('li > a')
    expect(links.at(0)?.find('.attention-dot').exists()).toBe(false)
    expect(links.at(1)?.text()).toBe('PreferencesLook here')
  })
})
