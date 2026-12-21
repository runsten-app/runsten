import { useI18n } from 'vue-i18n'
import type { Stats } from '@/entities/stats'
import { useFormat } from '@/shared/lib'

type Charges = Stats['totals']['charges']

export function useChargerEnergy() {
  const { t } = useI18n()
  const f = useFormat()
  function value(c: Charges) {
    return f.quantity(c.measured + c.estimated ? c.charger_kwh : null, 'kWh', 2)
  }
  function coverage(c: Charges) {
    const notes = []
    const missing = c.count - c.measured - c.estimated
    if (c.measured) notes.push(t('stats.charges.measured', c.measured))
    if (c.estimated) notes.push(t('stats.charges.estimated', c.estimated))
    if (missing > 0) notes.push(t('stats.charges.energyUnknown', missing))
    return notes
  }
  function amount(c: Charges['by_type']['ac']) {
    return c.count && !c.measured && !c.estimated ? null : c.charger_kwh
  }
  function summary(c?: Charges) {
    if (!c?.count) return t('stats.chart.energy.none')
    const parts = [t('stats.chart.energy.title')]
    for (const key of ['ac', 'dc', 'unknown'] as const) {
      const group = c.by_type[key]
      if (group.count)
        parts.push(t('stats.chart.energy.' + key) + ' ' + f.quantity(amount(group), 'kWh', 2))
    }
    return parts.join(' · ')
  }
  return { value, coverage, amount, summary }
}
