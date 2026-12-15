import { useEffect, useRef, useState } from 'react'
import { skipToken, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useLocation, useSearchParams } from 'react-router-dom'
import { CheckCircle2, CopyCheck, Files, LoaderCircle, ScanSearch, Video, X } from 'lucide-react'
import { type Page, api, clock, joinPath, useData } from './api'
import { pageFrom } from './filters'
import { useI18n } from './i18n'
import { Button, Loading, Pager, Problem } from './ui'
import { type Group, type Results, compare, sourceKey } from './duplicates/results'
import './duplicates/style.css'

const limit = 12
const resultsKey = ['duplicate-checks']

function useVerification(page: number) {
  const client = useQueryClient()
  // Keep checks during trips to video details. The cache expires when unused
  // and each entry is bound to a specific version of a video.
  const { data: results = {} } = useQuery<Results>({ queryKey: resultsKey, queryFn: skipToken })
  const request = useRef<AbortController | null>(null)
  const [progress, setProgress] = useState<{ key: string; index: number; total: number }>()
  const cancel = () => request.current?.abort()
  useEffect(() => cancel, [page])

  async function verify(groups: Group[]) {
    if (request.current) return
    const controller = new AbortController()
    request.current = controller
    const { signal } = controller
    const videos = groups.flatMap((group) =>
      group.videos.map((video) => ({ video, size_bytes: group.size_bytes })),
    )
    client.setQueryData<Results>(resultsKey, (previous) => {
      const next = { ...previous }
      for (const { video } of videos) delete next[sourceKey(video)]
      return next
    })
    try {
      for (const [index, { video, size_bytes }] of videos.entries()) {
        if (signal.aborted) break
        const key = sourceKey(video)
        setProgress({ key, index: index + 1, total: videos.length })
        let result: Results[string]
        try {
          const { sha256 } = await api<{ sha256: string }>(
            '/duplicates/' + video.id + '/verify',
            'POST',
            { source_version: video.source_version, size_bytes },
            signal,
          )
          if (!sha256) throw new Error('network')
          result = { hash: sha256 }
        } catch (e) {
          if (signal.aborted) break
          result = { error: e instanceof Error ? e.message : 'generic' }
        }
        client.setQueryData<Results>(resultsKey, (prev) => ({ ...prev, [key]: result }))
        if ('error' in result && ['duplicate_busy', 'network'].includes(result.error)) break
      }
    } finally {
      request.current = null
      setProgress(undefined)
    }
  }
  return { results, progress, verify, cancel }
}

function DuplicateGroup({ group, check }: { group: Group; check: ReturnType<typeof useVerification> }) {
  const { t, size } = useI18n()
  const loc = useLocation()
  const { results, progress, verify, cancel } = check
  const { status, matches, failed } = compare(group.videos, results)
  const running = group.videos.some((video) => sourceKey(video) === progress?.key)
  const [visible, setVisible] = useState(8)
  return (
    <article className="panel duplicate-group" aria-busy={running}>
      <header className="row flex-wrap">
        <h2 title={t('duplicate.bytes', { count: group.size_bytes })}>
          {group.size_bytes < 1 << 20
            ? t('duplicate.bytes', { count: group.size_bytes })
            : size(group.size_bytes)}
        </h2>
        <span className="muted">{t('total', { count: group.videos.length })}</span>
        <span className={'badge' + (matches.size ? ' exact-match' : '')}>
          {matches.size > 0 && <CopyCheck size={14} />}
          {t('duplicate.' + status, { count: matches.size })}
        </span>
        {!!failed && <span className="warning small">{t('duplicate.errors', { count: failed })}</span>}
        <Button
          className="small ml-auto"
          disabled={!!progress && !running}
          onClick={() => (running ? cancel() : verify([group]))}
        >
          {running ? <X /> : <ScanSearch />}
          {t(running ? 'cancel' : 'duplicate.verify')}
        </Button>
      </header>
      <div className="duplicate-files">
        {group.videos.slice(0, visible).map((video) => {
          const key = sourceKey(video)
          const result = results[key]
          const hash = result && 'hash' in result ? result.hash : undefined
          const set = hash && matches.get(hash)
          const path = joinPath(video.mount_path, video.relative_path)
          return (
            <div className="duplicate-file" key={key}>
              <Link to={'/videos/' + video.id} state={{ from: loc.pathname + loc.search }}>
                <div className="duplicate-image">
                  <Video size={20} />
                  {video.thumbnail_url && (
                    <img
                      key={video.thumbnail_url}
                      src={video.thumbnail_url}
                      loading="lazy"
                      alt=""
                      onError={(e) => {
                        e.currentTarget.hidden = true
                      }}
                    />
                  )}
                </div>
                <div className="min-w-0">
                  <h3 className="truncate" title={video.title}>
                    {video.title}
                  </h3>
                  <div className="muted truncate" title={path}>
                    {path}
                  </div>
                  <div className="row small muted tabular-nums">
                    <span>{clock(video.duration_ms)}</span>
                    {video.width && video.height ? (
                      <span>
                        {video.width} × {video.height}
                      </span>
                    ) : null}
                  </div>
                </div>
              </Link>
              {progress?.key === key ? (
                <span className="row small accent">
                  <LoaderCircle className="animate-spin" />
                  {t('duplicate.reading')}
                </span>
              ) : hash ? (
                <span className={'row small' + (set ? ' exact-match' : ' muted')} title={'SHA-256 · ' + hash}>
                  <CheckCircle2 />
                  {set ? t('duplicate.match', { count: set }) : t('duplicate.verified')}
                  <code>{hash.slice(0, 12)}</code>
                </span>
              ) : result && 'error' in result ? (
                <span className="warning small" role="alert">
                  {t('error.' + result.error)}
                </span>
              ) : null}
            </div>
          )
        })}
      </div>
      {visible < group.videos.length && (
        <Button className="small" onClick={() => setVisible(visible + 24)}>
          {t('duplicate.showMore', { count: group.videos.length - visible })}
        </Button>
      )}
    </article>
  )
}

export default function Duplicates() {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const page = pageFrom(params)
  const scroll = useRef<HTMLElement>(null)
  const { data, error, refetch } = useData<Page<Group>>(
    '/duplicates?limit=' + limit + '&offset=' + (page - 1) * limit,
  )
  const check = useVerification(page)
  const { progress } = check
  function setPage(next: number, replace = false) {
    setParams(next === 1 ? {} : { page: String(next) }, { replace })
  }
  useEffect(() => {
    scroll.current?.scrollTo(0, 0)
  }, [page])
  useEffect(() => {
    if (data && page > 1 && (page - 1) * limit >= data.total)
      setPage(Math.max(1, Math.ceil(data.total / limit)), true)
  }, [data, page])
  return (
    <section className="page duplicates" ref={scroll}>
      <header className="heading">
        <h1>{t('duplicates')}</h1>
        {data && <span className="count">{t('duplicate.groups', { count: data.total })}</span>}
        {progress ? (
          <div className="row ml-auto" role="status">
            <LoaderCircle className="animate-spin accent" />
            {t('duplicate.progress', progress)}
            <Button onClick={check.cancel}>{t('cancel')}</Button>
          </div>
        ) : data && data.items.length > 1 ? (
          <Button className="ml-auto" onClick={() => check.verify(data.items)}>
            <ScanSearch />
            {t('duplicate.verifyPage')}
          </Button>
        ) : null}
      </header>
      <p>{t('duplicate.hint')}</p>
      <Problem error={error} retry={refetch} />
      {!data ? (
        !error && <Loading />
      ) : data.items.length ? (
        <>
          {data.items.map((group) => (
            <DuplicateGroup key={group.size_bytes} group={group} check={check} />
          ))}
          <Pager allowJump page={page} total={data.total} limit={limit} setPage={setPage} />
        </>
      ) : (
        <div className="blank">
          <Files />
          <strong>{t('duplicate.empty')}</strong>
        </div>
      )}
    </section>
  )
}
