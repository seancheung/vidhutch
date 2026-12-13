import { useId, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ArrowDown, ArrowRight, ArrowUp, Plus, Trash2 } from 'lucide-react'
import {
  api,
  defaultTagExtraction,
  tagExtractionConfigured,
  type TagExtraction,
  type TitleRule,
} from '../api'
import { useI18n } from '../i18n'
import { Button, Input, Problem, Select, SwitchField } from '../ui'
import { SettingsSection } from './SettingsSection'

type TagErrors = Partial<Record<'pattern' | 'exclude_pattern', string>>
const limit = 32
const encoder = new TextEncoder()
const tooLong = (text: string) => encoder.encode(text).length > 1024
const literalInput = { spellCheck: false, autoCapitalize: 'off', autoCorrect: 'off', autoComplete: 'off' }
const tagPatterns = [
  ['pattern', 'lib.tagPattern'],
  ['exclude_pattern', 'lib.tagExclusion'],
] as const

function TagFields({
  value,
  onChange,
  errors,
}: {
  value: TagExtraction
  onChange: (value: TagExtraction) => void
  errors: TagErrors
}) {
  const { t } = useI18n()
  const id = useId()
  const configured = tagExtractionConfigured(value)
  return (
    <div className="lib-tag-fields">
      <SwitchField
        label={t('lib.tagAuto')}
        hint={t(
          !configured ? 'lib.tagDisabledHint' : value.enabled ? 'lib.tagAutoHint' : 'lib.tagManualHint',
        )}
        checked={value.enabled}
        disabled={!configured}
        onChange={(enabled) => onChange({ ...value, enabled })}
      />
      <SwitchField
        label={t('lib.tagRemove')}
        hint={t(value.enabled ? 'lib.tagRemoveHint' : 'lib.tagKeepHint')}
        checked={value.remove_from_title}
        disabled={!configured}
        onChange={(checked) => onChange({ ...value, remove_from_title: checked })}
      />
      {tagPatterns.map(([key, label]) => (
        <div key={key} className="col-span-full">
          <label htmlFor={id + key}>{t(label)}</label>
          <Input
            {...literalInput}
            id={id + key}
            value={value[key]}
            disabled={key === 'exclude_pattern' && !configured}
            placeholder={key === 'pattern' ? '\\.([a-z0-9]+)$' : '^(1080p|4k)$'}
            aria-describedby={id + key + '-hint'}
            aria-invalid={!!errors[key]}
            onChange={(event) => {
              const next = { ...value, [key]: event.target.value }
              if (!tagExtractionConfigured(next)) next.enabled = false
              onChange(next)
            }}
          />
          <p
            id={id + key + '-hint'}
            className={errors[key] ? 'warning' : undefined}
            role={errors[key] ? 'alert' : undefined}
          >
            {t(errors[key] ?? label + 'Hint')}
          </p>
        </div>
      ))}
    </div>
  )
}

export function useTitleRules(initial: TitleRule[], initialExtraction: TagExtraction = defaultTagExtraction) {
  const { t } = useI18n()
  const id = useId()
  const [open, setOpen] = useState(true)
  const [tagsOpen, setTagsOpen] = useState(true)
  const [tagDraft, setTagDraft] = useState(initialExtraction)
  const configured = tagExtractionConfigured(tagDraft)
  const extraction = configured ? tagDraft : { ...tagDraft, pattern: '', enabled: false }
  const [rows, setRows] = useState(() => initial.map((rule, key) => ({ key, rule })))
  const nextKey = useRef(initial.length)
  const rules = rows.map(({ rule }) => rule)
  const extractionChanged = JSON.stringify(extraction) !== JSON.stringify(initialExtraction)
  const rulesChanged = JSON.stringify(rules) !== JSON.stringify(initial)
  const changed = extractionChanged || rulesChanged
  const invalid = rules.findIndex((r) => !r.pattern || tooLong(r.pattern) || tooLong(r.replacement))
  const errors: TagErrors = {}
  if (configured) {
    if (tooLong(extraction.pattern)) errors.pattern = 'lib.tagPatternLength'
    if (tooLong(extraction.exclude_pattern)) errors.exclude_pattern = 'lib.tagPatternLength'
  }
  // Validate edited expressions with the same Go parser used by scans.
  const validate =
    invalid < 0 &&
    !errors.pattern &&
    !errors.exclude_pattern &&
    ((configured && extractionChanged) || (rulesChanged && rules.length > 0))
  const draft = { title_rules: rules, tag_extraction: extraction }
  const validation = useQuery({
    queryKey: ['title-validation', draft],
    queryFn: async ({ signal }) => {
      await new Promise((resolve) => setTimeout(resolve, 200))
      signal.throwIfAborted()
      return api<{ invalid_rule?: number }>('/titles/validate', 'POST', draft, signal)
    },
    enabled: validate,
    retry: false,
    gcTime: 0,
    staleTime: Infinity,
  })
  if (validation.error?.message === 'invalid_tag_pattern') errors.pattern = 'error.invalid_tag_pattern'
  if (validation.error?.message === 'invalid_tag_exclusion')
    errors.exclude_pattern = 'error.invalid_tag_exclusion'
  const tagError = errors.pattern ?? errors.exclude_pattern
  const errorIndex = invalid >= 0 ? invalid : (validation.data?.invalid_rule ?? 0) - 1
  const valid = !tagError && errorIndex < 0 && (!validate || validation.isSuccess)

  function update(index: number, change: Partial<TitleRule>) {
    setRows(rows.map((row, i) => (i === index ? { ...row, rule: { ...row.rule, ...change } } : row)))
  }
  function move(index: number, to: number) {
    const sorted = [...rows]
    sorted.splice(to, 0, ...sorted.splice(index, 1))
    setRows(sorted)
  }
  function add() {
    setRows([...rows, { key: nextKey.current++, rule: { mode: 'text', pattern: '', replacement: '' } }])
  }

  const fields = (
    <>
      <SettingsSection
        label={t('lib.tagExtraction')}
        badge={t(
          !configured ? 'lib.tagDisabled' : extraction.enabled ? 'lib.tagAutomatic' : 'lib.manualOnly',
        )}
        open={tagsOpen}
        onChange={setTagsOpen}
        error={tagError && t(tagError)}
      >
        <TagFields value={tagDraft} onChange={setTagDraft} errors={errors} />
      </SettingsSection>
      <SettingsSection
        label={t('lib.titleRules')}
        badge={rows.length}
        open={open}
        onChange={setOpen}
        error={errorIndex >= 0 ? t('error.invalid_title_rule') : undefined}
      >
        <p className="mt-3">{t('lib.titleRulesHint')}</p>
        {rows.map(({ key, rule }, i) => {
          const bad = i === errorIndex
          const longReplacement = bad && !!rule.pattern && !tooLong(rule.pattern) && tooLong(rule.replacement)
          const errorId = id + '-error-' + key
          return (
            <div
              key={key}
              className="lib-title-rule"
              role="group"
              aria-label={t('lib.ruleNumber', { n: i + 1 })}
            >
              <span className="muted tabular-nums">{i + 1}</span>
              <Select
                label={t('lib.ruleMode')}
                value={rule.mode}
                onChange={(value) => update(i, { mode: value === 'regex' ? 'regex' : 'text' })}
                items={[
                  { value: 'text', label: t('lib.ruleText') },
                  { value: 'regex', label: t('lib.ruleRegex') },
                ]}
              />
              <div className="row lib-rule-values">
                <Input
                  {...literalInput}
                  aria-label={t('lib.rulePattern')}
                  placeholder={t('lib.rulePattern')}
                  aria-invalid={bad && !longReplacement}
                  aria-describedby={bad && !longReplacement ? errorId : undefined}
                  value={rule.pattern}
                  onChange={(e) => update(i, { pattern: e.target.value })}
                />
                <ArrowRight className="muted" />
                <Input
                  {...literalInput}
                  aria-label={t('lib.ruleReplacement')}
                  placeholder={t('lib.ruleReplacement')}
                  aria-invalid={longReplacement}
                  aria-describedby={longReplacement ? errorId : undefined}
                  value={rule.replacement}
                  onChange={(e) => update(i, { replacement: e.target.value })}
                />
              </div>
              <div className="flex">
                {[
                  { label: 'lib.ruleUp', Icon: ArrowUp, disabled: i === 0, onClick: () => move(i, i - 1) },
                  {
                    label: 'lib.ruleDown',
                    Icon: ArrowDown,
                    disabled: i === rows.length - 1,
                    onClick: () => move(i, i + 1),
                  },
                  {
                    label: 'lib.removeRule',
                    Icon: Trash2,
                    onClick: () => setRows(rows.filter((row) => row.key !== key)),
                  },
                ].map(({ label, Icon, ...props }) => (
                  <Button
                    key={label}
                    variant="ghost"
                    className="icon small"
                    aria-label={t(label)}
                    title={t(label)}
                    {...props}
                  >
                    <Icon />
                  </Button>
                ))}
              </div>
              {bad && (
                <p className="warning col-span-full" role="alert" id={errorId}>
                  {t(
                    !rule.pattern ? 'lib.ruleRequired' : invalid >= 0 ? 'lib.ruleLength' : 'lib.ruleInvalid',
                    { n: i + 1 },
                  )}
                </p>
              )}
            </div>
          )
        })}
        <div className="row mt-3">
          <Button className="small" disabled={rows.length >= limit} onClick={add}>
            <Plus />
            {t('lib.addRule')}
          </Button>
          <span className="small muted">
            {rows.length} / {limit}
          </span>
        </div>
      </SettingsSection>
      {!tagError && <Problem error={validation.error} retry={validation.refetch} />}
    </>
  )
  return { rules, extraction, fields, valid, changed, hasError: !valid && !validation.isFetching }
}
