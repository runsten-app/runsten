import { useI18n } from 'vue-i18n'
import { useFormat } from '@/shared/lib'
import { statementDays, type StatementPeriod } from '../model/statementPeriod'

// usePeriodLabel names a statement's period: "November 2026", "Q4 2026".
export function usePeriodLabel() {
  const { t } = useI18n()
  const f = useFormat()
  return (p: StatementPeriod) =>
    p.kind === 'month'
      ? f.calendarMonth(statementDays(p).from)
      : t('statement.quarterOf', { quarter: p.index, year: p.year })
}
