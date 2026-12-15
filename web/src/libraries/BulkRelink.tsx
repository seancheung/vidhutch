import { useId, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { CheckCircle2, ExternalLink } from 'lucide-react'
import { Link } from 'react-router-dom'
import { api, clock, joinPath, type Library, useWrite } from '../api'
import { useI18n } from '../i18n'
import { Button, Input, Loading, Pager, Problem, Select } from '../ui'
import './bulk-relink.css'

type Match = {
  id: number
  title: string
  revision: number
  version: string
  mount_path: string
  relative_path: string
  size_bytes: number
  duration_ms: number | null
  width: number | null
  height: number | null
  ambiguous: boolean
  target: number | null
  target_title: string | null
  target_revision: number | null
  target_version: string | null
  target_mount: string | null
  target_path: string | null
}

const tabs = ['matched', 'ambiguous', 'unmatched'] as const
type Tab = (typeof tabs)[number]
const limit = 20
const group = (item: Match): Tab => (item.target ? 'matched' : item.ambiguous ? 'ambiguous' : 'unmatched')
const oldPath = (item: Match) => joinPath(item.mount_path, item.relative_path)
const newPath = (item: Match) => (item.target ? joinPath(item.target_mount!, item.target_path!) : '')

function FileLink({ id, title, path }: { id: number; title: string; path: string }) {
  return (
    <Link className="relink-file" target="_blank" rel="noopener" to={'/videos/' + id}>
      <strong>{title}</strong> <ExternalLink aria-hidden="true" />
      <span>{path}</span>
    </Link>
  )
}

export function BulkRelink({ library, close }: { library: Library; close: () => void }) {
  const { t, size } = useI18n()
  const path = '/libraries/' + library.id + '/relink'
  // Keep the exact rows the user reviewed, even if a scan emits events while the dialog is open.
  const dialogId = useId()
  const preview = useQuery({
    queryKey: ['relink-preview', path, dialogId],
    queryFn: ({ signal }) => api<{ items: Match[] }>(path, 'GET', undefined, signal),
    staleTime: Infinity,
    gcTime: 0,
  })
  const apply = useWrite<{ relinked: number }>()
  const [selected, setSelected] = useState(new Set<number>())
  const [tab, setTab] = useState<Tab>('matched')
  const [query, search] = useState('')
  const [page, setPage] = useState(1)
  const [review, setReview] = useState(false)
  const [title, setTitle] = useState('old')
  if (preview.error) return <Problem error={preview.error} retry={preview.refetch} />
  if (!preview.data || preview.isFetching) return <Loading />
  if (apply.data)
    return (
      <>
        <div className="notice" role="status">
          <CheckCircle2 />
          {t('lib.relinked', { count: apply.data.relinked })}
        </div>
        <div className="row justify-end mt-4">
          <Button variant="primary" onClick={close}>
            {t('close')}
          </Button>
        </div>
      </>
    )
  const items = preview.data.items
  const chosen = items.filter((item) => selected.has(item.id))
  const term = query.trim().toLowerCase()
  const shown = review
    ? chosen
    : items.filter(
        (item) =>
          group(item) === tab &&
          (!term ||
            [item.title, item.target_title, oldPath(item), newPath(item)].some((value) =>
              value?.toLowerCase().includes(term),
            )),
      )
  function toggle(rows: Match[], check: boolean) {
    const next = new Set(selected)
    for (const row of rows) {
      if (check) next.add(row.id)
      else next.delete(row.id)
    }
    setSelected(next)
  }
  function confirm(value: boolean) {
    setPage(1)
    setReview(value)
  }
  function submit() {
    const pairs = chosen.map((item) => ({
      id: item.id,
      target: item.target,
      title: item.title === item.target_title ? 'old' : title,
      revision: item.revision,
      version: item.version,
      targetRevision: item.target_revision,
      targetVersion: item.target_version,
    }))
    apply.mutate({ path, data: { pairs } })
  }
  const checked = shown.length > 0 && shown.every((item) => selected.has(item.id))
  return (
    <div className="relink-preview">
      <h3 className="wrap-anywhere">
        {library.name} · {t('lib.missing', { count: items.length })}
      </h3>
      {review ? (
        <>
          <p className="mt-2">{t('lib.relinkMerge')}</p>
          {chosen.some((item) => item.title !== item.target_title) && (
            <div className="row mt-3">
              {t('lib.relinkTitle')}
              <Select
                label={t('lib.relinkTitle')}
                value={title}
                items={['old', 'new'].map((value) => ({ value, label: t(value) }))}
                onChange={setTitle}
                disabled={apply.isPending}
              />
            </div>
          )}
        </>
      ) : (
        <>
          <p className="mt-2">{t('lib.relinkHint')}</p>
          <div className="row mt-3 flex-wrap">
            {tabs.map((key) => (
              <Button
                key={key}
                className="small"
                aria-pressed={tab === key}
                onClick={() => {
                  setTab(key)
                  search('')
                  setPage(1)
                }}
              >
                {t('lib.' + key)} · {items.filter((item) => group(item) === key).length}
              </Button>
            ))}
          </div>
          <Input
            type="search"
            value={query}
            placeholder={t('lib.relinkSearch')}
            aria-label={t('lib.relinkSearch')}
            onChange={(event) => {
              search(event.target.value)
              setPage(1)
            }}
          />
          {tab === 'matched' ? (
            <div className="row mt-2 flex-wrap">
              <Button className="small" disabled={!shown.length} onClick={() => toggle(shown, !checked)}>
                {t(checked ? 'lib.relinkDeselect' : 'lib.relinkSelect', { count: shown.length })}
              </Button>
              <Button
                className="small"
                variant="ghost"
                disabled={!selected.size}
                onClick={() => setSelected(new Set())}
              >
                {t('lib.relinkClear')}
              </Button>
            </div>
          ) : (
            <p className="mt-2">{t('lib.relinkManual')}</p>
          )}
        </>
      )}
      {shown.length ? (
        <ul className="relink-list" key={page + tab + review + query}>
          {shown.slice((page - 1) * limit, page * limit).map((item) => (
            <li key={item.id} data-selected={selected.has(item.id)}>
              {item.target && !review && (
                <input
                  type="checkbox"
                  aria-label={oldPath(item)}
                  checked={selected.has(item.id)}
                  onChange={(event) => toggle([item], event.target.checked)}
                />
              )}
              <div>
                <div className="relink-paths">
                  <div>
                    <small className="muted">{t('old')}</small>
                    <FileLink id={item.id} title={item.title} path={oldPath(item)} />
                  </div>
                  {item.target && (
                    <div>
                      <small className="accent">{t('new')}</small>
                      <FileLink id={item.target} title={item.target_title!} path={newPath(item)} />
                    </div>
                  )}
                </div>
                <small className="muted">
                  {size(item.size_bytes)} · {clock(item.duration_ms, true)}
                  {item.width && item.height ? ' · ' + item.width + '×' + item.height : ''}
                </small>
              </div>
            </li>
          ))}
        </ul>
      ) : (
        <p className="my-4">{t(tab === 'matched' && !term ? 'lib.noBulkMatches' : 'noneFound')}</p>
      )}
      <Pager page={page} total={shown.length} limit={limit} setPage={setPage} allowJump />
      <Problem
        error={apply.error}
        retry={() => {
          setSelected(new Set())
          confirm(false)
          apply.reset()
          void preview.refetch()
        }}
      />
      <div className="row justify-end mt-3 flex-wrap">
        <Button disabled={apply.isPending} onClick={review ? () => confirm(false) : close}>
          {t(review ? 'lib.relinkBack' : 'cancel')}
        </Button>
        <Button
          key={review ? 'submit' : 'review'}
          variant="primary"
          disabled={!selected.size || apply.isPending || !!apply.error}
          onClick={review ? submit : () => confirm(true)}
        >
          {t(review ? 'lib.relinkConfirm' : 'lib.relinkReview', { count: selected.size })}
        </Button>
      </div>
    </div>
  )
}
