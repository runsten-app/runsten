import { useI18n } from 'vue-i18n'
import type { Stats } from '@/entities/stats'
import { useFormat } from '@/shared/lib'

type Charges = Stats['totals']['charges']

export function useChargerEnergy() {
  const { t } = useI18n()
  const f = useFormat()
  function value(c: Charges) {
    return f.quantity(amount(c), 'kWh', 2)
  }
  function coverage(c: Charges) {
    const notes = []
    const missing = c.count - c.measured - c.estimated
    if (c.measured) notes.push(t('stats.charges.measured', c.measured))
    if (c.estimated) notes.push(t('stats.charges.estimated', c.estimated))
    if (missing > 0) notes.push(t('stats.charges.energyUnknown', missing))
    return notes
  }
  function amount(c: Pick<Charges, 'count' | 'measured' | 'estimated' | 'charger_kwh'>) {
    return c.count && !c.measured && !c.estimated ? null : c.charger_kwh
  }
  function summary(c?: Charges) {
    if (!c?.count) return t('stats.chart.energy.none')
    const parts = [t('stats.chart.energy.title')]
    const labels = {
      ac: t('stats.chart.energy.ac'),
      dc: t('stats.chart.energy.dc'),
      unknown: t('stats.chart.energy.unknown'),
    }
    for (const key of ['ac', 'dc', 'unknown'] as const) {
      const group = c.by_type[key]
      if (group.count) parts.push(labels[key] + ' ' + f.quantity(amount(group), 'kWh', 2))
    }
    return parts.join(' · ')
  }
  return { value, coverage, amount, summary }
}
