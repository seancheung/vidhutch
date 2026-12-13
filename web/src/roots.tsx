import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { ArrowUp, ChevronRight, Folder, Link2, TriangleAlert, FileVideo } from 'lucide-react'
import { clock, pathOf, joinPath, useData, useRoots, useWrite, type Page, type Item, type Scan } from './api'
import { useI18n } from './i18n'
import { Actions, Button, Input, Loading, Modal, Pager, Problem, Select } from './ui'

export function ScanInfo({ scan }: { scan: Scan }) {
  const { t } = useI18n()
  return (
    <div className="muted">
      {t('scanCounts', {
        total: scan.total_files,
        added: scan.new_files,
        changed: scan.modified_files,
        missing: scan.missing_files,
        failed: scan.failed_files,
      })}
    </div>
  )
}
export function ConfirmScan({ scan }: { scan: Scan }) {
  const { t } = useI18n(),
    [open, show] = useState(false)
  const action = useWrite(() => show(false))
  const submit = (accept: boolean) =>
    action.mutate({ path: '/scan-runs/' + scan.id + '/confirm', data: { accept } })
  return (
    <>
      <div className="notice warning flex-wrap">
        <TriangleAlert />
        {t('emptyWarning')}
        <Button onClick={() => submit(false)} disabled={action.isPending}>
          {t('cancelScan')}
        </Button>
        <Button onClick={() => show(true)}>{t('acceptEmpty')}</Button>
      </div>
      {!open && <Problem error={action.error} />}
      <Modal title={t('acceptEmpty')} open={open} onClose={() => show(false)}>
        <form
          onSubmit={(e) => {
            e.preventDefault()
            submit(true)
          }}
        >
          <p>{t('emptyWarning')}</p>
          <Actions
            danger
            close={() => show(false)}
            save={t('acceptEmpty')}
            error={action.error}
            disabled={action.isPending}
          />
        </form>
      </Modal>
    </>
  )
}
type Candidate = {
  target_id: number | null
  relative_path: string
  size_bytes: number
  modified_at: number
  duration_ms: number | null
}
function BrowseFiles({
  original,
  select,
  done,
}: {
  original: Item
  select: (v: Item) => void
  done: () => void
}) {
  const { t, size } = useI18n()
  const { data: roots } = useRoots()
  const available = roots?.filter((r) => r.available && r.enabled) || []
  const [selected, choose] = useState<number>()
  const root = available.find((r) => r.id === selected) || available[0]
  const [dir, changeDir] = useState(''),
    [file, pick] = useState('')
  const base = '/roots/' + root?.id
  const listing = useData<{ directories: string[]; files: string[] }>(
    base + '/browse?dir=' + encodeURIComponent(dir),
    !!root && !file,
  )
  const candidate = useData<Candidate>(base + '/candidate?path=' + encodeURIComponent(file), !!root && !!file)
  const preview = candidate.data
  const target = useData<Item>('/videos/' + preview?.target_id, !!preview?.target_id)
  const bind = useWrite(done)
  const full = (name: string) => (dir ? dir + '/' + name : name)
  if (!root) return <Problem error={new Error('root_unavailable')} />
  if (file)
    return (
      <>
        <Button
          variant="ghost"
          onClick={() => {
            pick('')
            bind.reset()
          }}
        >
          <ArrowUp />
          {t('parent')}
        </Button>
        <Problem error={candidate.error || target.error} />
        {(candidate.isLoading || target.isLoading) && <Loading />}
        {target.data && target.data.status === 'ready' && target.data.id !== original.id ? (
          <Button className="candidate" onClick={() => select(target.data!)}>
            {pathOf(target.data)}
            <ChevronRight />
          </Button>
        ) : preview?.target_id ? (
          <p className="warning">{t('waitingTarget')}</p>
        ) : (
          preview && (
            <form
              onSubmit={(e) => {
                e.preventDefault()
                bind.mutate({
                  path: '/videos/' + original.id + '/bind',
                  data: {
                    root_id: root.id,
                    relative_path: file,
                    revision: original.updated_at,
                    version: original.source_version,
                    size_bytes: preview.size_bytes,
                    modified_at: preview.modified_at,
                  },
                })
              }}
            >
              <div className="split my-4">
                {[original, preview].map((v, i) => (
                  <div className="panel" key={i}>
                    <strong>{t(i ? 'new' : 'old')}</strong>
                    <p>{i ? joinPath(root.mount_path, file) : pathOf(original)}</p>
                    <p>
                      {size(v.size_bytes)} · {clock(v.duration_ms)}
                    </p>
                  </div>
                ))}
              </div>
              <p>{t('unindexed')}</p>
              <Actions close={done} save={t('relink')} error={bind.error} disabled={bind.isPending} />
            </form>
          )
        )}
      </>
    )
  return (
    <div>
      <Select
        label={t('roots')}
        items={available.map((r) => ({ value: String(r.id), label: r.name + ' · ' + r.mount_path }))}
        value={String(root.id)}
        onChange={(v) => {
          choose(+v)
          changeDir('')
        }}
      />
      <div className="row my-3">
        {dir && (
          <Button
            variant="ghost"
            aria-label={t('parent')}
            onClick={() => changeDir(dir.split('/').slice(0, -1).join('/'))}
          >
            <ArrowUp />
          </Button>
        )}
        <p>{joinPath(root.mount_path, dir)}</p>
      </div>
      <Problem error={listing.error} retry={() => void listing.refetch()} />
      {listing.isLoading && <Loading />}
      {listing.data && !listing.data.directories.length && !listing.data.files.length && (
        <p>{t('folderEmpty')}</p>
      )}
      {listing.data?.directories.map((name) => (
        <Button className="candidate" variant="ghost" key={name} onClick={() => changeDir(full(name))}>
          <Folder />
          <span className="flex-1">{name}</span>
          <ChevronRight />
        </Button>
      ))}
      {listing.data?.files.map((name) => (
        <Button className="candidate" variant="ghost" key={name} onClick={() => pick(full(name))}>
          <FileVideo />
          <span className="flex-1">{name}</span>
          <ChevronRight />
        </Button>
      ))}
    </div>
  )
}
export function Relink({ video }: { video: Item }) {
  const { t, size } = useI18n(),
    [open, show] = useState(false)
  const [q, query] = useState(''),
    [page, setPage] = useState(1),
    [next, set] = useState<Item>(),
    [original, keep] = useState(video),
    [title, setTitle] = useState('old')
  const [browse, browsing] = useState(false)
  const candidates = useData<Page<Item>>(
    '/videos?available=1&limit=8&offset=' + (page - 1) * 8 + '&q=' + encodeURIComponent(q),
    open && !next && !browse,
  )
  const edit = useWrite(() => show(false))
  const oldNew = ['old', 'new']
  return (
    <>
      <Button
        onClick={() => {
          keep(video)
          set(undefined)
          setTitle('old')
          show(true)
          edit.reset()
        }}
      >
        <Link2 />
        {t('relink')}
      </Button>
      <Modal wide title={t('relink')} open={open} onClose={() => show(false)}>
        {!next && (
          <>
            <p>{t('findHint')}</p>
            <div className="row my-3">
              <Button aria-pressed={!browse} onClick={() => browsing(false)}>
                {t('indexed')}
              </Button>
              <Button aria-pressed={browse} onClick={() => browsing(true)}>
                {t('browseFiles')}
              </Button>
            </div>
          </>
        )}
        {!next && browse ? (
          <BrowseFiles original={original} select={set} done={() => show(false)} />
        ) : !next ? (
          <>
            <Input
              className="mt-3"
              placeholder={t('findFile')}
              aria-label={t('findFile')}
              value={q}
              onChange={(e) => {
                query(e.target.value)
                setPage(1)
              }}
            />
            <Problem error={candidates.error} />
            {candidates.isLoading && <Loading />}
            {candidates.data?.items.map((item) => (
              <Button className="candidate" variant="ghost" key={item.id} onClick={() => set(item)}>
                <span>{pathOf(item)}</span>
                <ChevronRight />
              </Button>
            ))}
            {candidates.data && !candidates.data.total && <p>{t('noneFound')}</p>}
            <Pager page={page} total={candidates.data?.total || 0} limit={8} setPage={setPage} />
          </>
        ) : (
          <form
            onSubmit={(e) => {
              e.preventDefault()
              edit.mutate({
                path: '/videos/' + video.id + '/relink',
                data: {
                  target: next.id,
                  revision: original.updated_at,
                  targetRevision: next.updated_at,
                  version: original.source_version,
                  targetVersion: next.source_version,
                  title,
                },
              })
            }}
          >
            <div className="split">
              {[original, next].map((v, i) => (
                <section key={v.id} className="panel">
                  <small className="accent">{t(oldNew[i])}</small>
                  <h3>{v.title}</h3>
                  <p>{pathOf(v)}</p>
                  <p>
                    {size(v.size_bytes)} · {clock(v.duration_ms)}
                  </p>
                  <p>{v.tags.join(' · ')}</p>
                  {v.markers.map((m) => (
                    <p key={m.id}>
                      {clock(m.position_ms, true)} · {m.name}
                    </p>
                  ))}
                </section>
              ))}
            </div>
            <div className="setting">
              {t('keepTitle')}
              <Select
                label={t('keepTitle')}
                items={oldNew.map((value) => ({ value, label: t(value) }))}
                value={title}
                onChange={setTitle}
              />
            </div>
            <p>{t('merge')}</p>
            <p>
              {t('merged', { count: original.markers.length + next.markers.length })} · {t('favoriteResult')}{' '}
              · {t(original.is_favorite || next.is_favorite ? 'on' : 'off')}
            </p>
            <Actions
              close={() => show(false)}
              save={t('relink')}
              disabled={edit.isPending}
              error={edit.error}
            />
          </form>
        )}
      </Modal>
    </>
  )
}
export function MissingFiles() {
  const { t } = useI18n()
  const [page, setPage] = useState(1)
  const missing = useData<Page<Item>>('/videos?status=missing&offset=' + (page - 1) * 60)
  useEffect(() => {
    if (page > 1 && missing.data && !missing.data.items.length) setPage(1)
  }, [page, missing.data])
  return (
    <section>
      <Problem error={missing.error} retry={() => void missing.refetch()} />
      {missing.data && missing.data.total > 0 && (
        <section className="panel mt-6">
          <h2>
            {t('missingList')} · {missing.data.total}
          </h2>
          {missing.data.items.map((item) => (
            <div className="setting" key={item.id}>
              <Link to={'/videos/' + item.id}>
                {item.title}
                <p>{pathOf(item)}</p>
              </Link>
              <Relink video={item} />
            </div>
          ))}
          <Pager page={page} total={missing.data.total} setPage={setPage} />
        </section>
      )}
    </section>
  )
}
