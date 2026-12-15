import { useState } from 'react'
import { Funnel, X } from 'lucide-react'
import { advancedKeys, withAdvanced } from '../filters'
import { Button, Input, Modal, Select, Problem } from '../ui'
import { useI18n } from '../i18n'
import { useData } from '../api'

type Props = { params: URLSearchParams; onApply: (params: URLSearchParams) => void }

export function Advanced({ params, onApply }: Props) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const count = advancedKeys.filter((k) => k !== 'tag_mode' && params.has(k)).length
  return (
    <>
      <Button
        className="icon resolution-filter"
        aria-label={t('advanced')}
        title={t('advanced')}
        aria-pressed={!!count}
        onClick={() => setOpen(true)}
      >
        <Funnel />
        {!!count && <span aria-hidden="true">{count}</span>}
      </Button>
      {open && <Editor params={params} close={() => setOpen(false)} onApply={onApply} />}
    </>
  )
}

function Editor({ params, onApply, close }: Props & { close: () => void }) {
  const { t } = useI18n()
  const [draft, setDraft] = useState(() => new URLSearchParams(params))
  const codecs = useData<{ codec: string }[]>('/video-codecs')
  const codecOptions = new Set((codecs.data ?? []).map((row) => row.codec))
  if (draft.get('codec')) codecOptions.add(draft.get('codec')!)
  const set = (key: string, value: string | string[]) => {
    const next = new URLSearchParams(draft)
    next.delete(key)
    for (const part of Array.isArray(value) ? value : [value]) if (part) next.append(key, part)
    if (key === 'tag' && next.has('tag') && next.get('tagged') === '0') next.delete('tagged')
    if (key === 'tagged' && value === '0') next.delete('tag')
    setDraft(next)
  }
  const get = (key: string) => draft.get(key) ?? ''
  const range = (key: 'seconds' | 'mb') => {
    const label = t('advanced.' + key)
    return (
      <div>
        <span>{label}</span>
        <div className="row">
          {(['min', 'max'] as const).map((bound) => {
            const k = bound + '_' + key
            const hint = t('advanced.' + bound)
            return (
              <Input
                key={k}
                type="number"
                inputMode="decimal"
                step={key === 'seconds' ? 0.001 : 0.000001}
                min={0}
                max={1e12}
                placeholder={hint}
                aria-label={label + ' · ' + hint}
                value={get(k)}
                onChange={(e) => set(k, e.target.value)}
              />
            )
          })}
        </div>
      </div>
    )
  }
  const select = (
    key: string,
    label: string,
    options: string[],
    labelFor = (v: string) => t('advanced.' + v),
  ) => (
    <div>
      <span>{t(label)}</span>
      <Select
        label={t(label)}
        value={get(key) || '_'}
        onChange={(v) => set(key, v === '_' ? '' : v)}
        items={[
          { value: '_', label: t('all') },
          ...options.map((value) => ({ value, label: labelFor(value) })),
        ]}
      />
    </div>
  )
  const invalid = ['seconds', 'mb'].some(
    (k) => get('max_' + k) && Number(get('min_' + k)) > Number(get('max_' + k)),
  )
  return (
    <Modal open wide title={t('advanced')} onClose={close}>
      <form
        className="advanced-form"
        onSubmit={(e) => {
          e.preventDefault()
          if (invalid) return
          const selected = withAdvanced(params, draft)
          for (const key of ['min_seconds', 'max_seconds', 'min_mb', 'max_mb']) {
            if (selected.has(key)) selected.set(key, String(Number(selected.get(key))))
          }
          onApply(selected)
          close()
        }}
      >
        <div className="advanced-grid">
          {range('seconds')}
          {range('mb')}
          {select('added_days', 'added', ['1', '7', '30', '90', '365'], (v) =>
            t('advanced.days', { count: Number(v) }),
          )}
          {select('orientation', 'advanced.orientation', ['landscape', 'portrait', 'square'])}
          {select('codec', 'player.videoCodec', [...codecOptions], (v) => v.toUpperCase())}
          {select('status', 'status', ['ready', 'pending', 'missing', 'failed'], (v) => t(v))}
          {select('thumbnail', 'thumbnail', ['1', '0'], (v) => t('advanced.thumbnail.' + v))}
          {select('edited', 'title', ['1', '0'], (v) => t('advanced.edited.' + v))}
        </div>
        <Problem error={codecs.error} />
        <div className="advanced-tags">
          <h3>{t('tags')}</h3>
          <div className="advanced-grid">
            {select('tagged', 'advanced.tagged', ['1', '0'], (v) => t('advanced.tagged.' + v))}
            <div>
              <span>{t('advanced.mode')}</span>
              <Select
                label={t('advanced.mode')}
                value={get('tag_mode') || 'all'}
                items={['all', 'any'].map((value) => ({ value, label: t('advanced.' + value) }))}
                onChange={(v) => set('tag_mode', v)}
              />
            </div>
            {(['tag', 'exclude_tag'] as const).map((key) => (
              <TagPicker
                key={key}
                label={t('advanced.' + key)}
                selected={draft.getAll(key)}
                change={(values) => set(key, values)}
              />
            ))}
          </div>
        </div>
        {invalid && (
          <p className="warning" role="alert">
            {t('advanced.invalid')}
          </p>
        )}
        <div className="row advanced-actions">
          <Button variant="ghost" onClick={() => setDraft(new URLSearchParams())}>
            {t('filter.reset')}
          </Button>
          <Button onClick={close}>{t('cancel')}</Button>
          <Button type="submit" variant="primary" disabled={invalid}>
            {t('filter.apply')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

function TagPicker({
  label,
  selected,
  change,
}: {
  label: string
  selected: string[]
  change: (tags: string[]) => void
}) {
  const { t } = useI18n()
  const [query, search] = useState('')
  const [focus, show] = useState(false)
  const { data, error } = useData<{ id: number; name: string }[]>(
    '/tags?' + new URLSearchParams({ q: query, limit: String(selected.length + 5) }),
    focus,
  )
  const options = data?.filter((row) => !selected.includes(row.name)).slice(0, 5) ?? []
  const add = (name: string) => {
    change([...selected, name])
    search('')
    show(false)
  }
  return (
    <div
      className="advanced-picker"
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget)) {
          show(false)
          search('')
        }
      }}
    >
      <span>{label}</span>
      <Input
        value={query}
        aria-label={label}
        placeholder={t('searchTags')}
        onChange={(e) => {
          search(e.target.value)
          show(true)
        }}
        onFocus={() => show(true)}
        onClick={() => show(true)}
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing) return
          if (e.key === 'Enter') {
            e.preventDefault()
            if (focus && options.length) add(options[0].name)
          }
          if (focus && e.key === 'Escape') {
            e.preventDefault()
            show(false)
          }
        }}
      />
      {focus && (
        <div className="advanced-suggestions">
          <Problem error={error} />
          {!options.length && !error && <p>{t(data ? 'noMatchingTags' : 'loading')}</p>}
          {options.map((row) => (
            <Button key={row.id} variant="ghost" onClick={() => add(row.name)}>
              {row.name}
            </Button>
          ))}
        </div>
      )}
      {!!selected.length && (
        <div className="row flex-wrap">
          {selected.map((name, index) => (
            <Button
              className="chip"
              key={index}
              onClick={() => change(selected.filter((_, i) => i !== index))}
              aria-label={t('remove') + ' ' + name}
            >
              {name}
              <X />
            </Button>
          ))}
        </div>
      )}
    </div>
  )
}
