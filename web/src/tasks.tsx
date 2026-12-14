import { useEffect, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import {
  Activity,
  BrushCleaning,
  ChevronRight,
  CircleStop,
  Film,
  Images,
  ListChecks,
  Pause,
  Play,
  RotateCcw,
  ScanLine,
  Tags,
  TextCursorInput,
  Video,
} from 'lucide-react'
import { useI18n } from './i18n'
import {
  clock,
  useData,
  useSummary,
  useWrite,
  type Job,
  type Page,
  type Scan,
  type Session,
  type Settings,
} from './api'
import { Actions, Button, Loading, Modal, Pager, Problem, Select } from './ui'
import { ConfirmScan, ScanInfo } from './roots'

const limit = 30
const tabs = [
  ['queue', ListChecks],
  ['scans', ScanLine],
  ['sessions', Activity],
] as const
const jobIcons: Record<string, typeof Images> = {
  scan: ScanLine,
  probe: Film,
  thumbnail: Images,
  marker_thumbnail: Images,
  extract_titles: TextCursorInput,
  extract_tags: Tags,
}
const types = Object.keys(jobIcons)
const states = ['queued', 'running', 'awaiting_confirmation', 'completed', 'failed', 'cancelled']

function QueueControls() {
  const { t } = useI18n()
  const { data, error, refetch } = useSummary()
  const toggle = useWrite()
  if (!data) return <Problem error={error} retry={refetch} />
  return (
    <div className="row ml-auto min-w-0 flex-wrap">
      <div className="small">
        <div className="muted">{t('queueState', { running: data.running, queued: data.queued })}</div>
        {data.paused && <div className="accent">{t('paused')}</div>}
        {data.playing && <div className="muted">{t('deferring')}</div>}
      </div>
      <Button
        disabled={toggle.isPending}
        onClick={() =>
          toggle.mutate({
            path: '/settings',
            method: 'PATCH',
            data: { 'queue.paused': !data.paused },
          })
        }
      >
        {data.paused ? <Play /> : <Pause />}
        {t(data.paused ? 'resume' : 'pause')}
      </Button>
      <Problem error={toggle.error} />
      {data.queued > 0 && <BulkJobAction operation="cancelAllJobs" />}
      {data.can_clear_jobs && <BulkJobAction operation="clearJobs" />}
    </div>
  )
}

function BulkJobAction({ operation }: { operation: 'cancelAllJobs' | 'clearJobs' }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const close = () => setOpen(false)
  const action = useWrite(close)
  const cancelQueued = operation === 'cancelAllJobs'
  return (
    <>
      <Button
        disabled={action.isPending}
        onClick={() => {
          action.reset()
          setOpen(true)
        }}
      >
        {cancelQueued ? <CircleStop /> : <BrushCleaning />}
        {t(operation)}
      </Button>
      <Modal open={open} title={t(operation)} onClose={close}>
        <form
          onSubmit={(event) => {
            event.preventDefault()
            action.mutate(
              cancelQueued ? { path: '/jobs/cancel-queued' } : { path: '/jobs', method: 'DELETE' },
            )
          }}
        >
          <p>{t(operation + 'Hint')}</p>
          <Actions
            danger
            save={t(operation)}
            close={close}
            disabled={action.isPending}
            error={action.error}
          />
        </form>
      </Modal>
    </>
  )
}

function JobAction({ id, status }: { id: number; status: string }) {
  const { t } = useI18n()
  const go = useNavigate()
  const action = useWrite<{ id: number } | null>((next) => {
    if (next) go('/tasks?tab=queue&id=' + next.id)
  })
  const active = status === 'running' || status === 'queued'
  if (!active && status !== 'failed' && status !== 'cancelled') return null
  const operation = active ? 'cancel' : 'retry'
  return (
    <div className="row flex-wrap">
      <Button
        className="small"
        disabled={action.isPending}
        onClick={() => action.mutate({ path: '/jobs/' + id + '/' + operation })}
      >
        {active ? <CircleStop /> : <RotateCcw />}
        {t(operation)}
      </Button>
      <Problem error={action.error} />
    </div>
  )
}

function Times({ item }: { item: Job | Scan }) {
  const { t, date } = useI18n()
  return (
    <div className="row flex-wrap small muted">
      <span>
        {t('start')} · {date(item.started_at)}
      </span>
      <span>
        {t('finish')} · {date(item.finished_at)}
      </span>
      {'attempts' in item && <span>{t('attempts', { count: item.attempts })}</span>}
    </div>
  )
}

function TaskError({ item }: { item: Job | Scan }) {
  const { t } = useI18n()
  const message = item.error_message && (
    <span className="block small warning">{t('error.' + item.error_message)}</span>
  )
  if (!item.error_detail) return message
  return (
    <details className="group small">
      <summary className="flex w-fit cursor-pointer flex-wrap items-center gap-x-2 gap-y-1">
        {message}
        <span className="accent inline-flex items-center gap-1">
          <ChevronRight size={14} className="group-open:rotate-90" />
          {t('errorDetails')}
        </span>
      </summary>
      <pre tabIndex={0} className="mt-2 max-h-64 overflow-auto rounded-lg bg-(--bg) p-3 whitespace-pre-wrap">
        {item.error_detail}
      </pre>
    </details>
  )
}

function JobRecord({ job }: { job: Job }) {
  const { t, locale } = useI18n()
  const Icon = jobIcons[job.type]
  const extraction = job.type === 'extract_titles' || job.type === 'extract_tags'
  return (
    <article className="record">
      <div className="min-w-0 flex-1 space-y-2">
        <div className="row flex-wrap">
          <Icon size={17} className="muted" />
          <strong>{t(job.type)}</strong>
          <span className="small muted">#{job.id}</span>
          <span
            className={
              'badge ' + (job.status === 'running' ? 'accent' : job.status === 'failed' ? 'warning' : '')
            }
          >
            {t(job.status)}
          </span>
          {job.type === 'scan' ? (
            <span className="small">{t('discovered', { count: job.total_files })}</span>
          ) : (
            job.progress != null && (
              <span className="small tabular-nums">
                {(job.progress / 100).toLocaleString(locale, { style: 'percent' })}
              </span>
            )
          )}
          {extraction && (
            <span className="small tabular-nums">
              {t('extractionProgress', {
                processed: job.processed_files,
                total: job.total_files,
                updated: job.updated_files,
              })}
            </span>
          )}
          {job.scan_run_id && (
            <Link
              className="small accent"
              to={
                job.status === 'awaiting_confirmation'
                  ? '/tasks?tab=scans'
                  : '/tasks?tab=queue&scan_run_id=' + job.scan_run_id
              }
            >
              {t('scanState', { id: job.scan_run_id })}
            </Link>
          )}
        </div>
        <div className="break-all">{job.target}</div>
        {extraction && job.status === 'running' && <p>{t('extractionCancelHint')}</p>}
        {job.mount_path && <small className="muted break-all">{job.mount_path}</small>}
        <Times item={job} />
        <TaskError item={job} />
      </div>
      <JobAction id={job.id} status={job.status} />
    </article>
  )
}

function ScanRecord({ scan }: { scan: Scan }) {
  const { t } = useI18n()
  return (
    <article className="record">
      <div className="min-w-0 flex-1 space-y-2">
        <div className="row flex-wrap">
          <strong className="break-all">{scan.root_name}</strong>
          <small className="muted break-all">{scan.mount_path}</small>
          <span className="small muted">{t('scanState', { id: scan.id })}</span>
          <span className="badge">{t(scan.status)}</span>
          <Link className="small accent" to={'/tasks?tab=queue&id=' + scan.job_id}>
            {t('viewJob', { id: scan.job_id })}
          </Link>
        </div>
        <ScanInfo scan={scan} />
        <Link className="row small accent w-fit" to={'/tasks?tab=queue&scan_run_id=' + scan.id}>
          {t('processing', { pending: scan.pending, errors: scan.errors })}
          <ChevronRight size={14} />
        </Link>
        <Times item={scan} />
        <TaskError item={scan} />
        {scan.status === 'awaiting_confirmation' && <ConfirmScan scan={scan} />}
      </div>
      <JobAction id={scan.job_id} status={scan.status} />
    </article>
  )
}

function History({ scans }: { scans: boolean }) {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const rawPage = Number(params.get('page'))
  const page = Number.isSafeInteger(rawPage) && rawPage > 0 ? rawPage : 1
  const query = new URLSearchParams({ limit: String(limit), offset: String((page - 1) * limit) })
  if (!scans) {
    for (const key of ['type', 'status', 'scan_run_id', 'id']) {
      const value = params.get(key)
      if (value) query.set(key, value)
    }
  }
  const { data, error, refetch } = useData<Page<Job | Scan>>((scans ? '/scan-runs?' : '/jobs?') + query)
  function change(key: string, value: string, replace = false) {
    const next = new URLSearchParams(params)
    if (key !== 'page') next.delete('page')
    if (value && value !== 'all') next.set(key, value)
    else next.delete(key)
    setParams(next, { replace })
  }
  useEffect(() => {
    if (data && page > 1 && (page - 1) * limit >= data.total) {
      change('page', String(Math.max(1, Math.ceil(data.total / limit))), true)
    }
  }, [page, data])
  function filter(key: string, label: string, options: string[]) {
    return (
      <Select
        label={t(label)}
        value={query.get(key) || 'all'}
        items={['all', ...options].map((value) => ({
          value,
          label: value === 'all' ? t(label) + ' · ' + t('all') : t(value),
        }))}
        onChange={(value) => change(key, value)}
      />
    )
  }
  return (
    <>
      {!scans && (
        <div className="row flex-wrap mb-4">
          {filter('type', 'jobType', types)}
          {filter('status', 'status', states)}
          {query.has('id') && (
            <span className="badge">
              {t('job')} #{query.get('id')}
            </span>
          )}
          {query.has('scan_run_id') && (
            <span className="badge">{t('scanState', { id: query.get('scan_run_id')! })}</span>
          )}
          {['type', 'status', 'scan_run_id', 'id'].some((key) => query.has(key)) && (
            <Button variant="ghost" onClick={() => setParams({ tab: 'queue' })}>
              {t('reset')}
            </Button>
          )}
        </div>
      )}
      <Problem error={error} retry={refetch} />
      {!data ? (
        !error && <Loading />
      ) : data.items.length ? (
        <div className="panel">
          {data.items.map((item) =>
            'job_id' in item ? (
              <ScanRecord key={item.id} scan={item} />
            ) : (
              <JobRecord key={item.id} job={item} />
            ),
          )}
        </div>
      ) : (
        <div className="blank">
          <ListChecks className="muted" />
          {t('noJobs')}
        </div>
      )}
      {data && (
        <Pager
          page={page}
          limit={limit}
          total={data.total}
          setPage={(next) => change('page', String(next))}
        />
      )}
    </>
  )
}

function Sessions() {
  const { t, date } = useI18n()
  const sessions = useData<Session[]>('/playback/sessions')
  const settings = useData<Settings>('/settings')
  const { refetch } = sessions
  const hasSessions = !!sessions.data?.length
  useEffect(() => {
    // Playback heartbeats advance the original timeline without invalidating
    // unrelated queries. Poll this tab only while there are active sessions.
    if (!hasSessions) return
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void refetch({ cancelRefetch: false })
    }, 5000)
    return () => window.clearInterval(timer)
  }, [hasSessions, refetch])
  const limit = settings.data?.['transcode.max_concurrent']
  const active = sessions.data?.filter((item) => item.mode === 'video' && item.state !== 'failed').length
  return (
    <>
      <Problem
        error={sessions.error || settings.error}
        retry={() => {
          void sessions.refetch()
          void settings.refetch()
        }}
      />
      {active != null && limit != null && <p className="muted mb-4">{t('capacity', { active, limit })}</p>}
      {!sessions.data ? (
        !sessions.error && <Loading />
      ) : sessions.data.length ? (
        <div className="panel">
          {sessions.data.map((item) => (
            <article key={item.id} className="record">
              <div className="space-y-2">
                <div className="row flex-wrap">
                  <Link className="row accent" to={'/videos/' + item.video_id}>
                    <Video size={17} />#{item.video_id}
                  </Link>
                  <strong>{t('player.' + item.mode)}</strong>
                  <span className="badge">{t('player.' + item.state)}</span>
                  <span className="tabular-nums">{clock(item.position_ms)}</span>
                </div>
                <div className="row flex-wrap muted small">
                  <span>
                    {t('start')} · {date(item.started_at)}
                  </span>
                  {item.mode !== 'direct' && (
                    <>
                      <span>
                        {t('player.backend')} · {t('player.' + item.backend)}
                      </span>
                      <span>
                        {t('player.decoder')} · {t('player.' + item.decoder)}
                      </span>
                      <span>
                        {t('player.encoder')} · {item.encoder === 'copy' ? t('player.copy') : item.encoder}
                      </span>
                    </>
                  )}
                  <span>
                    {t('player.audioCodec')} · {item.audio_codec || t('player.silent')}
                  </span>
                </div>
                {item.fallback && <p className="small accent">{t('player.' + item.fallback)}</p>}
                {item.error && (
                  <p className="small warning">{t('player.' + item.error, { limit: limit ?? 1 })}</p>
                )}
              </div>
            </article>
          ))}
        </div>
      ) : (
        <div className="blank">
          <Video className="muted" />
          {t('noSessions')}
        </div>
      )}
    </>
  )
}

export default function Tasks() {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const tab = tabs.find(([key]) => key === params.get('tab'))?.[0] ?? 'queue'
  return (
    <section className="page">
      <header className="heading flex-wrap">
        <h1>{t('tasks')}</h1>
        <QueueControls />
      </header>
      <div className="tabs mb-5 flex-wrap" role="group" aria-label={t('tasks')}>
        {tabs.map(([key, Icon]) => (
          <Button
            key={key}
            aria-pressed={key === tab}
            variant="ghost"
            onClick={() => setParams({ tab: key })}
          >
            <Icon />
            {t(key)}
          </Button>
        ))}
      </div>
      {tab === 'sessions' ? <Sessions /> : <History scans={tab === 'scans'} />}
    </section>
  )
}
