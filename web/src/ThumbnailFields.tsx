import { useId, useState } from 'react'
import type { ThumbnailSettings } from './api'
import { useI18n } from './i18n'
import { GridPicker, Input, Select, SwitchField } from './ui'

const labels = {
  max_edge: 'maxEdge',
  jpeg_quality: 'jpegQuality',
  start_offset: 'startOffset',
  end_offset: 'endOffset',
}
type NumericField = keyof typeof labels
const filters = [
  ['filter_black_frames', 'filterBlackFrames'],
  ['deduplicate_similar', 'deduplicateSimilar'],
] as const

function validNumber(key: NumericField, value: string) {
  if (key === 'jpeg_quality') return /^\d+$/.test(value) && +value >= 1 && +value <= 100
  if (key === 'max_edge') return /^\d+$/.test(value) && +value >= 16 && +value <= 8192
  return /^(?:\d+(?:\.\d{0,3})?|\.\d{1,3})$/.test(value) && +value <= 9007199254740
}

export function useThumbnailSettings(initial: ThumbnailSettings) {
  const { t } = useI18n()
  const hint = useId()
  const [settings, setSettings] = useState(initial)
  const [inputs, setInputs] = useState<Partial<Record<NumericField, string>>>({})
  const jpeg = settings.format === 'jpeg'
  const invalid = (Object.keys(labels) as NumericField[]).find(
    (key) => (key !== 'jpeg_quality' || jpeg) && !validNumber(key, inputs[key] ?? String(settings[key])),
  )
  const error = invalid
    ? t(invalid.endsWith('_offset') ? 'offsetLimit' : labels[invalid] + 'Limit')
    : undefined

  function numberField(key: NumericField) {
    const value = inputs[key] ?? String(settings[key])
    const offset = key.endsWith('_offset')
    return (
      <div>
        <span>{t(labels[key])}</span>
        <Input
          className="tabular-nums"
          aria-label={t(labels[key])}
          inputMode={offset ? 'decimal' : 'numeric'}
          value={value}
          aria-invalid={!validNumber(key, value)}
          aria-describedby={invalid === key ? hint + '-error' : offset ? hint : undefined}
          onChange={(event) => {
            const input = event.target.value
            setInputs({ ...inputs, [key]: input })
            // Keep the last valid quality if the user switches to WebP mid-edit.
            if (validNumber(key, input)) setSettings({ ...settings, [key]: Number(input) })
          }}
        />
      </div>
    )
  }

  const fields = (
    <>
      <div className="thumbnail-fields">
        <div className="thumbnail-grid">
          <span>{t('thumbGrid')}</span>
          <GridPicker
            rows={settings.rows}
            cols={settings.cols}
            onChange={(rows, cols) => setSettings({ ...settings, rows, cols })}
          />
        </div>
        {numberField('max_edge')}
        <div className={jpeg ? undefined : 'col-span-full'}>
          <span>{t('format')}</span>
          <Select
            label={t('format')}
            value={settings.format}
            items={['jpeg', 'webp'].map((value) => ({ value, label: t('format.' + value) }))}
            onChange={(format) => setSettings({ ...settings, format: format === 'jpeg' ? 'jpeg' : 'webp' })}
          />
        </div>
        {jpeg && numberField('jpeg_quality')}
        {numberField('start_offset')}
        {numberField('end_offset')}
        <p id={hint} className="small col-span-full -mt-2">
          {t('sampleHint')}
        </p>
        {filters.map(([key, label]) => (
          <SwitchField
            key={key}
            label={t(label)}
            hint={t(label + 'Hint')}
            checked={settings[key]}
            onChange={(checked) => setSettings({ ...settings, [key]: checked })}
          />
        ))}
      </div>
      {error && (
        <div id={hint + '-error'} className="notice warning" role="alert">
          {error}
        </div>
      )}
    </>
  )
  return { settings, valid: !invalid, error, fields }
}
