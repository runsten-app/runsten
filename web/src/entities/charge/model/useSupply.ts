import { useI18n } from 'vue-i18n'
import type { components } from '@/shared/api'
import { useFormat, type CurrencyUnit } from '@/shared/lib'

export function useSupply(mode: 'all' | 'costs' = 'all') {
  const { t } = useI18n()
  const f = useFormat()
  return (b: components['schemas']['SupplyTotals'], currency?: CurrencyUnit | null) => {
    const lines: string[] = []
    if (mode === 'all') {
      if (b.grid_kwh > 0 || b.unknown_kwh === 0)
        lines.push(t('supply.grid') + ' · ' + f.quantity(b.grid_kwh, 'kWh', 3))
      if (b.solar_kwh > 0 || b.unknown_kwh === 0)
        lines.push(t('supply.solar') + ' · ' + f.quantity(b.solar_kwh, 'kWh', 3))
      if (b.unknown_kwh > 0)
        lines.push(t('supply.unknown') + ' · ' + f.quantity(b.unknown_kwh, 'kWh', 3))
    }
    if (currency && b.grid_spend_minor !== null) {
      lines.push(t('supply.spend') + ' · ' + f.amount(b.grid_spend_minor, currency))
      lines.push(
        t('supply.forgone') +
          ' · ' +
          (b.forgone_minor === null ? f.unknown() : f.amount(b.forgone_minor, currency)),
      )
      lines.push(
        t('supply.savings') +
          ' · ' +
          (b.savings_minor === null ? f.unknown() : f.amount(b.savings_minor, currency)),
      )
    }
    return lines
  }
}
