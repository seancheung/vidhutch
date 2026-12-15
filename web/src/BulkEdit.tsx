import { useEffect, useMemo, useRef, useState } from 'react'
import { Heart, HeartOff, ListMinus, ListPlus, X } from 'lucide-react'
import { type Item, refresh, useWrite } from './api'
import { useI18n } from './i18n'
import { Actions, Button, Input, Modal, Pager, Problem } from './ui'
import { useTagInput } from './TagInput'
import './bulk.css'

type TagAction = 'add_tags' | 'remove_tags'
type Action = TagAction | 'favorite' | 'unfavorite'
type TagDraft = { action: TagAction; videos: Item[] }

const maxTags = 500

export function useBulkEdit(items: Item[], list: boolean) {
  const { t } = useI18n()
  const [ids, setIds] = useState(new Set<number>())
  const anchor = useRef<number | null>(null)
  const [dialog, open] = useState<TagDraft>()
  const write = useWrite<{ updated: number }>(() => open(undefined))
  const busy = write.isPending
  const selected = list ? items.filter((v) => ids.has(v.id)) : []
  const count = selected.length
  const all = count === items.length

  // BrowserRows is keyed by its server query, including offset. Keep selection
  // by ID across virtual scrolling but forget rows removed by a live refresh.
  useEffect(() => {
    if (count !== ids.size) setIds(new Set(selected.map((v) => v.id)))
    if (!list || count !== ids.size) anchor.current = null
  }, [list, count, ids.size])
  useEffect(() => {
    if (!list) {
      open(undefined)
      if (!write.isIdle && !busy) write.reset()
      return
    }
    if (!write.isSuccess) return
    const timer = window.setTimeout(write.reset, 3000)
    return () => window.clearTimeout(timer)
  }, [list, busy, write.isIdle, write.isSuccess, write.reset])

  if (!list) return null

  function selectPage(checked: boolean) {
    setIds(new Set(checked ? items.map((v) => v.id) : []))
    anchor.current = null
    write.reset()
  }

  function toggle(id: number, checked: boolean, shift: boolean) {
    const index = items.findIndex((v) => v.id === id)
    const from = shift ? items.findIndex((v) => v.id === anchor.current) : -1
    const range = from < 0 ? [items[index]] : items.slice(Math.min(from, index), Math.max(from, index) + 1)
    const next = new Set(ids)
    for (const row of range) {
      if (checked) next.add(row.id)
      else next.delete(row.id)
    }
    setIds(next)
    anchor.current = id
    write.reset()
  }

  function apply(action: Action, rows: Item[], tags?: string[]) {
    if (busy || !rows.length) return
    const videos = rows.map((v) => ({ id: v.id, revision: v.updated_at, version: v.source_version }))
    write.mutate(
      { path: '/videos/bulk-edit', data: { action, videos, tags } },
      {
        onError: (e) => {
          if (e.message === 'conflict') void refresh(['catalog'])
        },
      },
    )
  }
  function start(action: TagAction) {
    write.reset()
    open({ action, videos: selected })
  }
  function close() {
    if (busy) return
    open(undefined)
    write.reset()
  }

  const checkbox = (v: Item) => (
    <label className="video-check" title={t('bulk.select', { name: v.title })}>
      <input
        type="checkbox"
        aria-label={t('bulk.select', { name: v.title })}
        checked={ids.has(v.id)}
        disabled={busy}
        onChange={(e) => toggle(v.id, e.target.checked, (e.nativeEvent as MouseEvent).shiftKey)}
      />
    </label>
  )
  const controls = [
    { label: 'bulk.add', Icon: ListPlus, run: () => start('add_tags'), disabled: false },
    {
      label: 'bulk.remove',
      Icon: ListMinus,
      run: () => start('remove_tags'),
      disabled: !selected.some((v) => v.tags.length),
    },
    {
      label: 'like',
      Icon: Heart,
      run: () => apply('favorite', selected),
      disabled: selected.every((v) => v.is_favorite),
    },
    {
      label: 'unlike',
      Icon: HeartOff,
      run: () => apply('unfavorite', selected),
      disabled: selected.every((v) => !v.is_favorite),
    },
  ]
  const bar = (
    <div className="bulk-strip">
      <div className="bulk-bar video-columns" role="group" aria-label={t('bulk.edit')}>
        <label className="video-check" title={t('bulk.page')}>
          <input
            type="checkbox"
            aria-label={t('bulk.page')}
            checked={all}
            disabled={busy}
            ref={(el) => {
              if (el) el.indeterminate = count > 0 && !all
            }}
            onChange={(e) => selectPage(e.target.checked)}
          />
        </label>
        {count ? (
          <div className="bulk-actions">
            <span className="accent">{t('bulk.selected', { count })}</span>
            {controls.map(({ label, Icon, run, disabled }) => (
              <Button
                key={label}
                className="small"
                disabled={busy || disabled}
                title={t(label)}
                aria-label={t(label)}
                onClick={run}
              >
                <Icon />
                <span>{t(label)}</span>
              </Button>
            ))}
            <Button
              className="small icon"
              variant="ghost"
              disabled={busy}
              title={t('bulk.clear')}
              aria-label={t('bulk.clear')}
              onClick={() => selectPage(false)}
            >
              <X />
            </Button>
          </div>
        ) : (
          <>
            <Button variant="bare" className="bulk-page" onClick={() => selectPage(true)} disabled={busy}>
              {t('bulk.page')}
            </Button>
            <span className="compact-tags">{t('tags')}</span>
            <span className="compact-resolution">{t('resolution')}</span>
            <span className="compact-size">{t('size')}</span>
            <span className="bulk-duration">{t('duration')}</span>
          </>
        )}
      </div>
      {!dialog && <Problem error={write.error} />}
      {write.data && (
        <div className="bulk-result" role="status">
          {t('bulk.updated', { count: write.data.updated })}
        </div>
      )}
      {dialog && (
        <TagDialog
          {...dialog}
          close={close}
          busy={busy}
          error={write.error}
          apply={(tags) => apply(dialog.action, dialog.videos, tags)}
        />
      )}
    </div>
  )
  return { bar, checkbox }
}

type TagProps = TagDraft & {
  close: () => void
  busy: boolean
  error: Error | null
  apply: (tags: string[]) => void
}
function TagDialog(props: TagProps) {
  const { t } = useI18n()
  const remove = props.action === 'remove_tags'
  return (
    <Modal open title={t(remove ? 'bulk.remove' : 'bulk.add')} onClose={props.close}>
      <p>{t(remove ? 'bulk.removeHint' : 'bulk.addHint', { count: props.videos.length })}</p>
      {remove ? <RemoveTags {...props} /> : <AddTags {...props} />}
    </Modal>
  )
}

function AddTags({ close, apply, busy, error }: TagProps) {
  const { t } = useI18n()
  const { fields, tags } = useTagInput()
  const valid = tags.length > 0 && tags.length <= maxTags
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        if (valid) apply(tags)
      }}
    >
      <fieldset disabled={busy}>{fields}</fieldset>
      {tags.length > maxTags && <p role="alert">{t('bulk.limit', { count: maxTags })}</p>}
      <Actions save={t('filter.apply')} disabled={busy || !valid} error={error} close={close} />
    </form>
  )
}

function RemoveTags({ videos, close, apply, busy, error }: TagProps) {
  const { t } = useI18n()
  const [query, search] = useState('')
  const [page, setPage] = useState(1)
  const [tags, choose] = useState(new Set<string>())
  const counts = useMemo(() => {
    const byTag = new Map<string, number>()
    for (const v of videos) for (const tag of v.tags) byTag.set(tag, (byTag.get(tag) ?? 0) + 1)
    return [...byTag].sort(([a], [b]) => a.localeCompare(b))
  }, [videos])
  const filtered = counts.filter(([name]) => name.toLowerCase().includes(query.trim().toLowerCase()))
  const limit = 30
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        if (tags.size) apply([...tags])
      }}
    >
      <fieldset disabled={busy}>
        <Input
          aria-label={t('searchTags')}
          placeholder={t('searchTags')}
          value={query}
          onChange={(e) => {
            search(e.target.value)
            setPage(1)
          }}
        />
        <div className="bulk-tags" key={page + ':' + query}>
          {filtered.slice((page - 1) * limit, page * limit).map(([name, count]) => (
            <label key={name}>
              <input
                type="checkbox"
                aria-label={name}
                checked={tags.has(name)}
                disabled={tags.size >= maxTags && !tags.has(name)}
                onChange={(e) => {
                  const next = new Set(tags)
                  if (e.target.checked) next.add(name)
                  else next.delete(name)
                  choose(next)
                }}
              />
              <span className="truncate" title={name}>
                {name}
              </span>
              <span className="muted">{t('total', { count })}</span>
            </label>
          ))}
          {!filtered.length && <p>{t('noMatchingTags')}</p>}
        </div>
        <Pager total={filtered.length} page={page} setPage={setPage} limit={limit} />
        {tags.size >= maxTags && <p role="status">{t('bulk.limit', { count: maxTags })}</p>}
        {!!tags.size && (
          <div className="row flex-wrap mt-3">
            {[...tags].map((tag) => (
              <Button
                className="chip"
                key={tag}
                onClick={() => {
                  const next = new Set(tags)
                  next.delete(tag)
                  choose(next)
                }}
              >
                {tag}
                <X />
              </Button>
            ))}
          </div>
        )}
      </fieldset>
      <Actions save={t('filter.apply')} disabled={busy || !tags.size} danger error={error} close={close} />
    </form>
  )
}
