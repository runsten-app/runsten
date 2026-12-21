<script setup lang="ts">
import { mdiCheck, mdiClose, mdiFileUploadOutline } from '@mdi/js'
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type {
  ReceiptApplyResult,
  ReceiptCandidate,
  ReceiptLine,
  ReceiptMatchStatus,
  ReceiptPreview,
} from '@/entities/charge'
import { isApiError } from '@/shared/api'
import { currencyUnit, parseAmount, useFormat } from '@/shared/lib'
import { ErrorSummary } from '@/shared/ui'
import { useApplyReceipts, usePreviewReceipts } from '../composables/useReceiptImport'
import {
  buildApplyItems,
  candidateKey,
  chosenCandidate,
  foreignCurrencies,
  initReviewRows,
  isSelectable,
  MAX_AMOUNT_MINOR,
  parseExchangeRate,
  previewCounts,
  resolvedAmountMinor,
  safeMinorDigits,
  type ReviewRow,
} from '../model/review'

// ReceiptImport lets the driver upload one or more charging receipt or monthly statement
// files (Runsten CSV, or Factur-X / ZUGFeRD PDF or XML) under Settings → Costs, review
// the account-wide matching preview (with optional manual exchange-rate conversion for
// foreign-currency receipts), and apply the confirmed entered costs atomically.
const props = defineProps<{
  currency: string | null
  vehicleLabels: Map<string, string>
}>()

const { t } = useI18n()
const f = useFormat()
const { previewReceipts, error: previewError, reset: resetPreviewError } = usePreviewReceipts()
const {
  applyReceipts,
  isPending: applyPending,
  error: applyError,
  reset: resetApplyError,
} = useApplyReceipts()

const uploadId = 'receipt-import-upload'
const picker = ref<HTMLInputElement | null>(null)
const heading = ref<HTMLElement | null>(null)
const applySummaryRef = ref<InstanceType<typeof ErrorSummary> | null>(null)
const statusText = ref('')
const preview = ref<ReceiptPreview | null>(null)
const previewLoading = ref(false)
const rows = ref<ReviewRow[]>([])
const rates = ref<Record<string, string>>({})
const rateTouched = ref<Record<string, boolean>>({})
const overrideTouched = ref<Record<string, boolean>>({})
const appliedReport = ref<ReceiptApplyResult | null>(null)
let previewGeneration = 0
const reviewedFiles = ref<File[]>([])
const matchesChanged = ref(false)

const accountCurrency = computed(() => preview.value?.currency ?? props.currency)
const accountUnit = computed(() =>
  accountCurrency.value ? currencyUnit(accountCurrency.value) : null,
)
const accountDigits = computed(() => accountUnit.value?.minor_digits ?? 2)
const showVehicles = computed(() => props.vehicleLabels.size > 1)

const foreignCodes = computed(() =>
  preview.value ? foreignCurrencies(preview.value.items, accountCurrency.value) : [],
)
const counts = computed(() => (preview.value ? previewCounts(preview.value.items) : null))
const built = computed(() => buildApplyItems(rows.value, rates.value, accountCurrency.value))
const selectedCount = computed(() => rows.value.filter((r) => r.selected).length)
const multipleFiles = computed(() => {
  if (!preview.value) return false
  const names = new Set(preview.value.items.map((i) => i.file))
  return names.size > 1
})

const previewErrorText = computed(() => {
  const e = previewError.value
  if (!e) return null
  if (isApiError(e, 'invalid_file')) return t('receiptImport.error.file', { message: e.message })
  if (isApiError(e, 'invalid_body')) return t('receiptImport.error.tooLarge')
  if (isApiError(e, 'network')) return t('receiptImport.error.network')
  return t('receiptImport.error.internal')
})

const applyErrorText = computed(() => {
  if (matchesChanged.value) return t('receiptImport.error.matchesChanged')
  const e = applyError.value
  if (!e) return null
  if (isApiError(e, 'charge_has_cost')) return t('receiptImport.error.chargeHasCost')
  if (isApiError(e, 'duplicate_receipt')) return t('receiptImport.error.duplicateReceipt')
  if (isApiError(e, 'imported_charge')) return t('receiptImport.error.importedCharge')
  if (isApiError(e, 'not_found')) return t('receiptImport.error.notFound')
  if (isApiError(e, 'invalid_body')) return t('receiptImport.error.invalidBody')
  if (isApiError(e, 'network')) return t('receiptImport.error.network')
  return t('receiptImport.error.internal')
})

function statusLabel(status: ReceiptMatchStatus): string {
  switch (status) {
    case 'matched':
      return t('receiptImport.status.matched')
    case 'ambiguous':
      return t('receiptImport.status.ambiguous')
    case 'conflict':
      return t('receiptImport.status.conflict')
    case 'currency_mismatch':
      return t('receiptImport.status.currencyMismatch')
    case 'already_imported':
      return t('receiptImport.status.alreadyImported')
    case 'unavailable':
      return t('receiptImport.status.unavailable')
    case 'unmatched':
      return t('receiptImport.status.unmatched')
  }
}

function statusColor(status: ReceiptMatchStatus): string {
  switch (status) {
    case 'matched':
      return 'success'
    case 'unavailable':
    case 'ambiguous':
      return 'warning'
    case 'conflict':
      return 'warning'
    case 'currency_mismatch':
      return 'info'
    case 'already_imported':
    case 'unmatched':
      return 'default'
  }
}

function formatLinePeriod(line: ReceiptLine): string {
  const start = line.billing_period_start_date_only
    ? f.calendarDay(line.billing_period_start)
    : f.time(line.billing_period_start)
  if (!line.billing_period_end) return start
  if (
    line.billing_period_start_date_only &&
    line.billing_period_end_date_only &&
    line.billing_period_start === line.billing_period_end
  ) {
    return start
  }
  const end = line.billing_period_end_date_only
    ? f.calendarDay(line.billing_period_end)
    : f.time(
        line.billing_period_end,
        line.billing_period_start_date_only ? undefined : f.dayKey(line.billing_period_start),
      )
  return `${start} – ${end}`
}

function formatReceiptAmount(line: ReceiptLine): string {
  const digits = safeMinorDigits(line.currency_code)
  try {
    return f.majorAmount(line.gross_amount, { code: line.currency_code, minor_digits: digits })
  } catch {
    return `${line.gross_amount.toFixed(digits)} ${line.currency_code}`
  }
}

function formatAccountAmount(minor: number): string {
  if (!accountUnit.value) return String(minor)
  return f.amount(minor, accountUnit.value)
}

function existingCostText(existing: NonNullable<ReceiptCandidate['existing_cost']>): string {
  const amount = formatAccountAmount(existing.amount_minor)
  return existing.note
    ? t('receiptImport.existingCostWithNote', { amount, note: existing.note })
    : t('receiptImport.existingCost', { amount })
}

function candidateLabel(c: ReceiptCandidate): string {
  const parts: string[] = []
  if (showVehicles.value) {
    const label = props.vehicleLabels.get(c.vehicle_id)
    if (label) parts.push(label)
  }
  parts.push(f.bounds(c.start))
  if (c.place) {
    parts.push(c.place.name)
  } else if (c.address) {
    parts.push(c.address)
  }
  if (c.type) parts.push(c.type)
  if (c.energy_grid_kwh !== null) parts.push(f.quantity(c.energy_grid_kwh, 'kWh'))
  if (c.existing_cost !== null) {
    parts.push(
      t('receiptImport.candidate.hasCost', {
        amount: formatAccountAmount(c.existing_cost.amount_minor),
      }),
    )
  }
  return parts.join(' · ')
}

function candidateOptions(row: ReviewRow) {
  return row.item.candidates.map((c) => ({
    value: candidateKey(c),
    title: candidateLabel(c),
  }))
}

function rateError(code: string): string | undefined {
  if (!rateTouched.value[code]) return undefined
  const raw = (rates.value[code] ?? '').trim()
  if (!raw) return undefined
  return parseExchangeRate(raw) === null ? t('receiptImport.exchangeRate.invalid') : undefined
}

function onRateBlur(code: string) {
  if ((rates.value[code] ?? '').trim() !== '') {
    rateTouched.value = { ...rateTouched.value, [code]: true }
  }
}

function rowConversion(row: ReviewRow) {
  return resolvedAmountMinor(row, rates.value, accountDigits.value)
}

function convertedText(row: ReviewRow): string | null {
  if (row.item.status !== 'currency_mismatch') return null
  const minor = rowConversion(row).minor
  if (minor === null) return null
  return t('receiptImport.convertedAmount', { amount: formatAccountAmount(minor) })
}

function singleCandidateText(row: ReviewRow): string {
  const first = row.item.candidates[0]
  return first ? t('receiptImport.matchedCharge', { charge: candidateLabel(first) }) : ''
}

function rowExistingCostText(row: ReviewRow): string | null {
  const existing = chosenCandidate(row)?.existing_cost
  return existing ? existingCostText(existing) : null
}

function rowOverrideError(row: ReviewRow): string | undefined {
  if (!overrideTouched.value[row.key]) return undefined
  const raw = row.overrideAmount.trim()
  if (!raw) return undefined
  const parsed = parseAmount(raw, accountDigits.value)
  return parsed === null || parsed > MAX_AMOUNT_MINOR
    ? t('receiptImport.overrideAmount.invalid')
    : undefined
}

function onOverrideBlur(row: ReviewRow) {
  if (row.overrideAmount.trim() !== '') {
    overrideTouched.value = { ...overrideTouched.value, [row.key]: true }
  }
}

function onRateInput(code: string, value: string) {
  const prevValid = parseExchangeRate(rates.value[code] ?? '') !== null
  rates.value = { ...rates.value, [code]: value }
  const nowValid = parseExchangeRate(value) !== null
  resetApplyError()
  if (!prevValid && nowValid) {
    for (const row of rows.value) {
      if (
        row.excluded ||
        row.item.status !== 'currency_mismatch' ||
        row.item.line.currency_code !== code
      ) {
        continue
      }
      const cand = chosenCandidate(row)
      if (
        cand &&
        (cand.existing_cost === null || row.replace) &&
        rowConversion(row).minor !== null
      ) {
        row.selected = true
      }
    }
  } else if (prevValid && !nowValid) {
    for (const row of rows.value) {
      if (
        row.item.status === 'currency_mismatch' &&
        row.item.line.currency_code === code &&
        row.overrideAmount.trim() === ''
      ) {
        row.selected = false
      }
    }
  }
}

function onOverrideInput(row: ReviewRow, value: string) {
  row.overrideAmount = value
  resetApplyError()
  const cand = chosenCandidate(row)
  const valid = value.trim() !== '' && rowConversion(row).minor !== null
  if (valid && cand && (cand.existing_cost === null || row.replace)) {
    row.excluded = false
    row.selected = true
  } else if (rowConversion(row).minor === null) {
    row.selected = false
  }
}

function onCandidateChange(row: ReviewRow, key: string | null) {
  row.candidateKey = key
  row.replace = false
  row.excluded = false
  resetApplyError()
  const cand = chosenCandidate(row)
  if (!cand) {
    row.selected = false
    return
  }
  const hasAmount = rowConversion(row).minor !== null
  row.selected = cand.existing_cost === null && hasAmount
}

function onReplaceToggle(row: ReviewRow, value: boolean | null) {
  const checked = Boolean(value)
  row.replace = checked
  resetApplyError()
  if (checked) {
    row.excluded = false
    const hasAmount = rowConversion(row).minor !== null
    if (chosenCandidate(row) && hasAmount) row.selected = true
  } else {
    const cand = chosenCandidate(row)
    if (cand?.existing_cost !== null) row.selected = false
  }
}

function onSelectToggle(row: ReviewRow, value: boolean | null) {
  const checked = Boolean(value)
  row.selected = checked
  row.excluded = !checked
  resetApplyError()
  if (!checked) row.replace = false
}

function canCheckRow(row: ReviewRow): boolean {
  if (!isSelectable(row, accountCurrency.value)) return false
  const cand = chosenCandidate(row)
  if (!cand) return false
  if (row.item.status === 'currency_mismatch' && rowConversion(row).minor === null) return false
  return true
}

function choose() {
  picker.value?.click()
}

function clearRates() {
  rates.value = {}
  rateTouched.value = {}
  overrideTouched.value = {}
}

async function picked(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files ?? [])
  input.value = ''
  if (!files.length) return
  matchesChanged.value = false
  reviewedFiles.value = []
  statusText.value = ''
  appliedReport.value = null
  resetPreviewError()
  resetApplyError()
  const generation = ++previewGeneration
  previewLoading.value = true
  try {
    const res = await previewReceipts(files)
    if (generation !== previewGeneration) return
    reviewedFiles.value = files
    preview.value = res
    rows.value = initReviewRows(res.items)
    clearRates()
    statusText.value = t('receiptImport.previewLoaded', { n: res.items.length }, res.items.length)
  } catch {
    if (generation !== previewGeneration) return
    preview.value = null
    rows.value = []
    clearRates()
  } finally {
    if (generation === previewGeneration) previewLoading.value = false
  }
}

async function clearPreview(restoreFocus = true) {
  previewGeneration++
  reviewedFiles.value = []
  matchesChanged.value = false
  previewLoading.value = false
  preview.value = null
  rows.value = []
  clearRates()
  resetPreviewError()
  resetApplyError()
  if (restoreFocus) {
    await nextTick()
    document.getElementById(uploadId)?.focus()
  }
}

watch(
  () => props.currency,
  (next, prev) => {
    if (next !== prev) void clearPreview(false)
  },
)

async function submitApply() {
  if (!built.value.canApply || previewLoading.value || applyPending.value || !preview.value) return
  resetApplyError()
  matchesChanged.value = false
  const generation = previewGeneration
  const selection = built.value.items
  const reviewed = preview.value
  previewLoading.value = true
  try {
    // A corrected or withdrawn reading can move a suggestion to a different
    // charge while the driver reviews the file. Never silently accept a new target.
    const fresh = await previewReceipts(reviewedFiles.value)
    if (generation !== previewGeneration || selection !== built.value.items) return
    if (
      fresh.currency !== reviewed.currency ||
      rows.value.some(
        (row, i) => row.selected && JSON.stringify(row.item) !== JSON.stringify(fresh.items[i]),
      )
    ) {
      preview.value = fresh
      rows.value = initReviewRows(fresh.items).map((row) => ({
        ...row,
        selected: false,
        excluded: true,
      }))
      clearRates()
      matchesChanged.value = true
      await nextTick()
      applySummaryRef.value?.focus()
      return
    }
    const res = await applyReceipts(selection)
    reviewedFiles.value = []
    previewGeneration++
    previewLoading.value = false
    appliedReport.value = res
    preview.value = null
    rows.value = []
    clearRates()
    await nextTick()
    heading.value?.focus()
    statusText.value = t('receiptImport.applied', { n: res.applied }, res.applied)
  } catch {
    if (generation !== previewGeneration) return
    await nextTick()
    if (previewError.value) heading.value?.focus()
    else applySummaryRef.value?.focus()
  } finally {
    if (generation === previewGeneration) previewLoading.value = false
  }
}
</script>

<template>
  <section class="receipt-import" aria-labelledby="settings-receipts-title">
    <h3 id="settings-receipts-title" ref="heading" tabindex="-1" class="text-title-medium mb-1">
      {{ t('receiptImport.title') }}
    </h3>
    <p class="text-body-medium text-medium-emphasis mb-3">{{ t('receiptImport.help') }}</p>

    <v-alert v-if="!props.currency" type="info" variant="tonal" class="no-currency mb-4">
      {{ t('receiptImport.noCurrency') }}
    </v-alert>

    <v-alert
      v-if="appliedReport"
      type="success"
      variant="tonal"
      :title="t('receiptImport.doneTitle')"
      class="apply-report mb-4"
    >
      <p class="text-body-medium">
        {{ t('receiptImport.applied', { n: appliedReport.applied }, appliedReport.applied) }}
      </p>
      <p v-if="appliedReport.replaced > 0" class="text-body-medium">
        {{ t('receiptImport.replaced', { n: appliedReport.replaced }, appliedReport.replaced) }}
      </p>
    </v-alert>

    <v-alert
      v-if="previewErrorText"
      type="error"
      variant="tonal"
      :title="t('receiptImport.error.summary')"
      class="preview-error mb-4"
    >
      <p class="text-body-medium">{{ previewErrorText }}</p>
    </v-alert>

    <input
      ref="picker"
      type="file"
      multiple
      accept=".csv,text/csv,.xml,application/xml,text/xml,.pdf,application/pdf"
      class="picker d-none"
      tabindex="-1"
      aria-hidden="true"
      @change="picked"
    />
    <v-btn
      :id="uploadId"
      :prepend-icon="mdiFileUploadOutline"
      :loading="previewLoading"
      :disabled="!props.currency || applyPending"
      variant="tonal"
      color="primary"
      class="upload-btn"
      aria-describedby="receipt-import-hint"
      @click="choose"
    >
      {{ t('receiptImport.upload') }}
    </v-btn>
    <p id="receipt-import-hint" class="hint text-body-small text-medium-emphasis mt-2 mb-4">
      {{ t('receiptImport.hint') }}
    </p>

    <div v-if="preview" class="preview-panel mt-4">
      <v-alert
        v-if="preview.invalid_rows.length"
        type="warning"
        variant="tonal"
        :title="
          t(
            'receiptImport.invalidRows.title',
            { n: preview.invalid_rows.length },
            preview.invalid_rows.length,
          )
        "
        class="invalid-rows mb-4"
      >
        <ul class="pl-4">
          <li v-for="(inv, idx) in preview.invalid_rows" :key="idx" class="text-body-small">
            {{
              t('receiptImport.invalidRows.item', {
                file: inv.file,
                row: inv.row,
                message: inv.message,
              })
            }}
          </li>
        </ul>
      </v-alert>

      <v-alert
        v-for="code in foreignCodes"
        :key="code"
        type="info"
        variant="tonal"
        class="exchange-rate-box mb-4"
      >
        <p class="text-body-medium mb-3">
          {{
            t('receiptImport.exchangeRate.prompt', {
              from: code,
              to: accountCurrency ?? '',
            })
          }}
        </p>
        <v-text-field
          :model-value="rates[code] ?? ''"
          :label="
            t('receiptImport.exchangeRate.label', {
              from: code,
              to: accountCurrency ?? '',
            })
          "
          :prefix="t('receiptImport.exchangeRate.prefix', { from: code })"
          :suffix="accountCurrency ?? ''"
          :error-messages="rateError(code)"
          :aria-invalid="rateError(code) ? 'true' : 'false'"
          inputmode="decimal"
          density="compact"
          bg-color="surface"
          hide-details="auto"
          class="exchange-rate-input"
          @update:model-value="(v) => onRateInput(code, String(v ?? ''))"
          @blur="onRateBlur(code)"
        />
      </v-alert>

      <div v-if="counts" class="summary-chips d-flex flex-wrap ga-2 mb-4">
        <v-chip v-if="counts.matched" size="small" color="success" variant="tonal">
          {{ t('receiptImport.summary.matched', { n: counts.matched }, counts.matched) }}
        </v-chip>
        <v-chip v-if="counts.ambiguous" size="small" color="warning" variant="tonal">
          {{ t('receiptImport.summary.ambiguous', { n: counts.ambiguous }, counts.ambiguous) }}
        </v-chip>
        <v-chip v-if="counts.conflict" size="small" color="warning" variant="tonal">
          {{ t('receiptImport.summary.conflict', { n: counts.conflict }, counts.conflict) }}
        </v-chip>
        <v-chip v-if="counts.currency_mismatch" size="small" color="info" variant="tonal">
          {{
            t(
              'receiptImport.summary.currencyMismatch',
              { n: counts.currency_mismatch },
              counts.currency_mismatch,
            )
          }}
        </v-chip>
        <v-chip v-if="counts.already_imported" size="small" variant="tonal">
          {{
            t(
              'receiptImport.summary.alreadyImported',
              { n: counts.already_imported },
              counts.already_imported,
            )
          }}
        </v-chip>
        <v-chip v-if="counts.unavailable" size="small" color="warning" variant="tonal">
          {{ t('receiptImport.status.unavailable') }} ({{ counts.unavailable }})
        </v-chip>
        <v-chip v-if="counts.unmatched" size="small" variant="tonal">
          {{ t('receiptImport.summary.unmatched', { n: counts.unmatched }, counts.unmatched) }}
        </v-chip>
      </div>

      <p v-if="!rows.length" class="text-body-medium text-medium-emphasis mb-4">
        {{ t('receiptImport.empty') }}
      </p>

      <fieldset v-for="row in rows" :key="row.key" class="review-row row-fieldset mb-3">
        <legend class="d-sr-only">
          {{
            t('receiptImport.rowGroup', {
              row: row.item.row,
              amount: formatReceiptAmount(row.item.line),
            })
          }}
        </legend>
        <v-card>
          <v-card-text class="py-3">
            <div class="row-header d-flex align-start ga-2">
              <v-checkbox-btn
                :model-value="row.selected"
                :disabled="!canCheckRow(row)"
                :aria-label="
                  t('receiptImport.selectRow', {
                    row: row.item.row,
                    amount: formatReceiptAmount(row.item.line),
                  })
                "
                class="row-select mt-n1"
                @update:model-value="(v) => onSelectToggle(row, v)"
              />
              <div class="row-body flex-grow-1">
                <div class="d-flex flex-wrap align-center ga-2 mb-1">
                  <v-chip
                    size="small"
                    :color="statusColor(row.item.status)"
                    variant="tonal"
                    class="row-status"
                  >
                    {{ statusLabel(row.item.status) }}
                  </v-chip>
                  <span class="text-title-small font-weight-medium">
                    {{ formatReceiptAmount(row.item.line) }}
                  </span>
                  <span
                    v-if="convertedText(row)"
                    class="converted-amount text-title-small text-primary font-weight-medium"
                  >
                    {{ convertedText(row) }}
                  </span>
                  <span class="text-body-medium text-medium-emphasis">
                    {{ formatLinePeriod(row.item.line) }}
                  </span>
                  <span
                    v-if="row.item.line.billed_quantity_kwh !== null"
                    class="text-body-small text-medium-emphasis"
                  >
                    {{ f.quantity(row.item.line.billed_quantity_kwh, 'kWh') }}
                  </span>
                  <span v-if="multipleFiles" class="text-body-small text-medium-emphasis">
                    {{ t('receiptImport.source', { file: row.item.file, row: row.item.row }) }}
                  </span>
                </div>

                <p
                  v-if="row.item.line.note || row.item.line.delivery_location"
                  class="text-body-small text-medium-emphasis mb-2"
                >
                  <span v-if="row.item.line.note">{{ row.item.line.note }}</span>
                  <span v-if="row.item.line.note && row.item.line.delivery_location"> · </span>
                  <span v-if="row.item.line.delivery_location">
                    {{ row.item.line.delivery_location }}
                  </span>
                </p>

                <template
                  v-if="row.item.candidates.length === 1 && row.item.status !== 'ambiguous'"
                >
                  <p class="candidate-summary text-body-small mb-1">
                    {{ singleCandidateText(row) }}
                  </p>
                </template>

                <template v-else-if="row.item.candidates.length > 0">
                  <v-select
                    :model-value="row.candidateKey"
                    :items="candidateOptions(row)"
                    :label="t('receiptImport.chooseCharge')"
                    item-title="title"
                    item-value="value"
                    clearable
                    density="compact"
                    hide-details="auto"
                    class="candidate-select my-2"
                    @update:model-value="(v) => onCandidateChange(row, v)"
                  />
                </template>

                <p
                  v-else-if="row.item.status === 'currency_mismatch' && accountCurrency"
                  class="text-body-small text-medium-emphasis mb-0"
                >
                  {{ t('receiptImport.currencyMismatchUnmatched') }}
                </p>

                <div
                  v-if="
                    row.item.status === 'currency_mismatch' &&
                    row.item.candidates.length > 0 &&
                    accountCurrency
                  "
                  class="override-box mt-2"
                >
                  <v-text-field
                    :model-value="row.overrideAmount"
                    :label="t('receiptImport.overrideAmount.label', { currency: accountCurrency })"
                    :placeholder="
                      t('receiptImport.overrideAmount.placeholder', { currency: accountCurrency })
                    "
                    :suffix="accountCurrency"
                    :error-messages="rowOverrideError(row)"
                    :aria-invalid="rowOverrideError(row) ? 'true' : 'false'"
                    inputmode="decimal"
                    density="compact"
                    hide-details="auto"
                    class="override-input"
                    @update:model-value="(v) => onOverrideInput(row, String(v ?? ''))"
                    @blur="onOverrideBlur(row)"
                  />
                </div>

                <div v-if="rowExistingCostText(row)" class="conflict-box mt-2">
                  <p class="text-body-small text-warning mb-1">
                    {{ rowExistingCostText(row) }}
                  </p>
                  <v-checkbox
                    :model-value="row.replace"
                    :label="t('receiptImport.replaceExisting')"
                    density="compact"
                    hide-details
                    class="replace-checkbox"
                    @update:model-value="(v) => onReplaceToggle(row, v)"
                  />
                </div>

                <p
                  v-if="built.issues.duplicateTargets.has(row.key)"
                  class="text-body-small text-error mt-1 mb-0"
                >
                  {{ t('receiptImport.error.duplicateTarget') }}
                </p>
                <p
                  v-if="built.issues.needsReplace.has(row.key)"
                  class="text-body-small text-error mt-1 mb-0"
                >
                  {{ t('receiptImport.error.needsReplace') }}
                </p>
                <p
                  v-if="built.issues.invalidConversion.has(row.key)"
                  class="text-body-small text-error mt-1 mb-0"
                >
                  {{ t('receiptImport.error.needsConversion') }}
                </p>
              </div>
            </div>
          </v-card-text>
        </v-card>
      </fieldset>

      <ErrorSummary
        v-if="applyErrorText"
        ref="applySummaryRef"
        :title="t('receiptImport.error.applySummary')"
        :items="[{ text: applyErrorText }]"
        class="apply-error"
      />

      <div class="actions d-flex flex-wrap ga-2 mt-4">
        <v-btn
          :prepend-icon="mdiCheck"
          :loading="applyPending"
          :disabled="!built.canApply || (previewLoading && !reviewedFiles.length)"
          :aria-busy="previewLoading || applyPending"
          :aria-disabled="previewLoading || applyPending"
          color="primary"
          variant="flat"
          class="apply-btn"
          @click="submitApply"
        >
          {{ t('receiptImport.apply', { n: selectedCount }, selectedCount) }}
        </v-btn>
        <v-btn
          :prepend-icon="mdiClose"
          :disabled="applyPending"
          variant="text"
          class="clear-btn"
          @click="clearPreview()"
        >
          {{ t('receiptImport.clear') }}
        </v-btn>
      </div>
    </div>

    <p role="status" class="status d-sr-only">{{ statusText }}</p>
  </section>
</template>

<style scoped>
.exchange-rate-input,
.override-input {
  max-width: 18rem;
}
.row-fieldset {
  border: 0;
  margin: 0;
  padding: 0;
  min-width: 0;
}
.row-select {
  flex: 0 0 auto;
}
.row-body {
  min-width: 0;
}
h3:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}
</style>
