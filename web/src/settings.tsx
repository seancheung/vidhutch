import { useState, type ReactNode } from 'react'
import {
  ChartNoAxesColumn,
  Check,
  CircleQuestionMark,
  Cpu,
  Languages,
  ListChecks,
  LoaderCircle,
  MonitorPlay,
  Save,
  Video,
} from 'lucide-react'
import { languages, useI18n, usePrefs } from './i18n'
import { resolutions, useData, useWrite, type Hardware, type Resolution, type Settings } from './api'
import { Button, Loading, options, Problem, Select, Switch } from './ui'
import { LauncherHelp } from './LauncherHelp'

function Setting({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="setting flex-wrap gap-3">
      <span>{label}</span>
      {children}
    </div>
  )
}

interface Statistics {
  libraries: number
  videos: number
  tags: number
  markers: number
  thumbnails: number
  thumbnail_bytes: number
  marker_thumbnails: number
  marker_bytes: number
  covers: number
  cover_bytes: number
  unknown_covers: number
  unknown_markers: number
}

function StatisticsPanel() {
  const { t, locale, size } = useI18n()
  const { data, error, refetch } = useData<Statistics>('/statistics')
  if (error) return <Problem error={error} retry={refetch} />
  if (!data) return <Loading />
  const images = [
    { label: 'videoImages', count: data.thumbnails, bytes: data.thumbnail_bytes, color: 'var(--accent)' },
    { label: 'markerImages', count: data.marker_thumbnails, bytes: data.marker_bytes, color: '#75c7bc' },
    { label: 'libraryCovers', count: data.covers, bytes: data.cover_bytes, color: '#a49bea' },
  ]
  const total = images.reduce((sum, image) => sum + image.bytes, 0)
  const unknown = data.unknown_covers + data.unknown_markers
  return (
    <section className="panel tabular-nums">
      <h2 className="row mb-4">
        <ChartNoAxesColumn size={19} />
        {t('statistics')}
      </h2>
      <dl className="statistics-counts">
        {(['libraries', 'videos', 'tags', 'markers'] as const).map((key) => (
          <div key={key}>
            <dt className="small muted">{t(key)}</dt>
            <dd className="text-lg font-semibold">{data[key].toLocaleString(locale)}</dd>
          </div>
        ))}
      </dl>
      <div className="mt-4 flex justify-between border-t border-[var(--border)] pt-4 font-semibold">
        <span>{t('imageStorage')}</span>
        <span>{size(total)}</span>
      </div>
      <div aria-hidden="true" className="my-3 flex h-2 overflow-hidden rounded-full bg-[var(--border)]">
        {images.map(({ label, bytes, color }) => (
          <div key={label} style={{ flexGrow: bytes, backgroundColor: color }} />
        ))}
      </div>
      <table className="w-full text-right">
        <thead className="small muted">
          <tr>
            <th className="text-left font-normal">{t('imageType')}</th>
            <th className="font-normal">{t('imageCount')}</th>
            <th className="font-normal">{t('size')}</th>
          </tr>
        </thead>
        <tbody>
          {images.map(({ label, count, bytes, color }) => (
            <tr key={label}>
              <th scope="row" className="py-1 text-left font-normal">
                <span className="mr-2 inline-block size-2 rounded-full" style={{ backgroundColor: color }} />
                {t(label)}
              </th>
              <td>{count.toLocaleString(locale)}</td>
              <td>{size(bytes)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {unknown > 0 && <p className="small muted mt-2">{t('unknownImageSizes', { count: unknown })}</p>}
    </section>
  )
}

function HardwareTest({ limit }: { limit: number }) {
  const { t } = useI18n()
  const test = useWrite<Hardware[]>()
  return (
    <div className="mt-4">
      <Button disabled={test.isPending} onClick={() => test.mutate({ path: '/hardware/test' })}>
        {test.isPending ? <LoaderCircle className="animate-spin" /> : <Cpu />}
        {t(test.isPending ? 'loading' : 'hardware')}
      </Button>
      {test.error?.message === 'transcode_busy' ? (
        <div className="notice warning" role="alert">
          {t('player.transcode_busy', { limit })}
        </div>
      ) : (
        <Problem error={test.error} />
      )}
      <div aria-live="polite">
        {test.data?.map((result) => (
          <div key={result.backend} className="mt-4">
            <div className="row flex-wrap">
              <strong>{t('player.' + result.backend)}</strong>
              <code className="small muted">{result.encoder}</code>
              <span className={'ml-auto badge ' + (result.available ? 'accent' : '')}>
                {t(result.available ? 'available' : 'unavailable')}
              </span>
            </div>
            {result.error && <p className="small">{t('player.' + result.error)}</p>}
          </div>
        ))}
      </div>
    </div>
  )
}

type SettingsDraft = Partial<Omit<Settings, 'transcode.hardware_backends'>>

function SettingsForm({ settings }: { settings: Settings }) {
  const { t } = useI18n()
  const prefs = usePrefs()
  // Keep a sparse draft so refreshes preserve edits and update untouched fields.
  const [draft, setDraft] = useState<SettingsDraft>({})
  const [player, setPlayer] = useState<string>()
  const [help, showHelp] = useState(false)
  const [saved, setSaved] = useState(false)
  const save = useWrite<Settings>()
  const busy = save.isPending
  const current = { ...settings, ...draft }
  const changes = Object.fromEntries(
    Object.entries(draft).filter(([key, value]) => value !== settings[key as keyof Settings]),
  ) as SettingsDraft
  const dirty = !!Object.keys(changes).length || (player != null && player !== prefs.player)

  function edit(values: SettingsDraft) {
    setDraft((previous) => ({ ...previous, ...values }))
    setSaved(false)
    save.reset()
  }

  async function submit() {
    if (Object.keys(changes).length) {
      try {
        await save.mutateAsync({ path: '/settings', method: 'PATCH', data: changes })
      } catch {
        // The mutation exposes the localized error and leaves the draft intact.
        return
      }
    }
    if (player) prefs.update({ player })
    setPlayer(undefined)
    setDraft({})
    setSaved(true)
  }

  function integer(
    key: 'queue.concurrency' | 'transcode.max_concurrent' | 'hls.segment_duration',
    label: string,
    max: number,
  ) {
    return (
      <Setting label={t(label)}>
        <Select
          label={t(label)}
          items={options(max)}
          value={String(current[key])}
          onChange={(value) => edit({ [key]: Number(value) })}
        />
      </Setting>
    )
  }

  return (
    <section className="page">
      <header className="heading flex-wrap">
        <h1>{t('settings')}</h1>
        <div className="row ml-auto">
          {saved && (
            <span className="row accent small" role="status">
              <Check size={16} />
              {t('saved')}
            </span>
          )}
          <Button variant="primary" form="preferences" type="submit" disabled={!dirty || busy}>
            {busy ? <LoaderCircle className="animate-spin" /> : <Save />}
            {t('saveSettings')}
          </Button>
        </div>
      </header>
      <Problem error={save.error} />
      <form
        id="preferences"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          if (dirty && !busy) void submit()
        }}
      >
        <fieldset disabled={busy} className="grid gap-5 xl:grid-cols-2 items-start">
          <div className="space-y-5 min-w-0">
            <section className="panel">
              <h2 className="row mb-3">
                <Languages size={19} />
                {t('interface')}
              </h2>
              <Setting label={t('language')}>
                <Select
                  label={t('language')}
                  value={prefs.locale}
                  items={languages}
                  onChange={(locale) => prefs.update({ locale: locale === 'en' ? 'en' : 'zh-CN' })}
                />
              </Setting>
              <Setting label={t('showCollectionsInSidebar')}>
                <Switch
                  label={t('showCollectionsInSidebar')}
                  checked={prefs.showCollectionsInSidebar}
                  onChange={(showCollectionsInSidebar) => prefs.update({ showCollectionsInSidebar })}
                />
              </Setting>
            </section>
            <section className="panel">
              <h2 className="row mb-3">
                <ListChecks size={19} />
                {t('queue')}
              </h2>
              {integer('queue.concurrency', 'queueConcurrency', 8)}
            </section>
            <section className="panel">
              <h2 className="row mb-3">
                <MonitorPlay size={19} />
                {t('external')}
              </h2>
              <Setting label={t('preferred')}>
                <Select
                  label={t('preferred')}
                  items={['mpv', 'vlc'].map((value) => ({ value, label: t(value) }))}
                  value={player ?? prefs.player}
                  onChange={(value) => {
                    setPlayer(value)
                    setSaved(false)
                  }}
                />
              </Setting>
              <Setting label={t('launcher')}>
                <Button aria-haspopup="dialog" onClick={() => showHelp(true)}>
                  <CircleQuestionMark />
                  {t('help')}
                </Button>
              </Setting>
            </section>
            <StatisticsPanel />
          </div>
          <div className="space-y-5 min-w-0">
            <section className="panel">
              <h2 className="row mb-3">
                <Video size={19} />
                {t('webPlay')}
              </h2>
              <Setting label={t('showTimelineMarkers')}>
                <Switch
                  label={t('showTimelineMarkers')}
                  checked={current['player.show_timeline_markers']}
                  onChange={(value) => edit({ 'player.show_timeline_markers': value })}
                />
              </Setting>
              <Setting label={t('generateMarkerThumbnails')}>
                <Switch
                  label={t('generateMarkerThumbnails')}
                  checked={current['player.generate_marker_thumbnails']}
                  onChange={(value) => edit({ 'player.generate_marker_thumbnails': value })}
                />
              </Setting>
              <Setting label={t('defaultMuted')}>
                <Switch
                  label={t('defaultMuted')}
                  checked={current['player.default_muted']}
                  onChange={(value) => edit({ 'player.default_muted': value })}
                />
              </Setting>
              <Setting label={t('acceleration')}>
                <Select
                  label={t('acceleration')}
                  value={current['transcode.acceleration']}
                  items={['auto', 'cpu', ...settings['transcode.hardware_backends']].map((value) => ({
                    value,
                    label: t(value === 'auto' ? value : 'player.' + value),
                  }))}
                  onChange={(value) => edit({ 'transcode.acceleration': value })}
                />
              </Setting>
              <Setting label={t('fallback')}>
                <Switch
                  label={t('fallback')}
                  checked={current['transcode.cpu_fallback']}
                  disabled={current['transcode.acceleration'] === 'cpu'}
                  onChange={(value) => edit({ 'transcode.cpu_fallback': value })}
                />
              </Setting>
              {integer('transcode.max_concurrent', 'maxTranscodes', 8)}
              <Setting label={t('maxResolution')}>
                <Select
                  label={t('maxResolution')}
                  value={String(current['transcode.max_resolution'])}
                  items={resolutions.map((value) => ({
                    value: String(value),
                    label: value === 0 ? t('originalResolution') : value + 'p',
                  }))}
                  onChange={(value) => edit({ 'transcode.max_resolution': Number(value) as Resolution })}
                />
                <p className="small muted basis-full">{t('maxResolutionHint')}</p>
              </Setting>
              {integer('hls.segment_duration', 'segment', 12)}
              <HardwareTest limit={settings['transcode.max_concurrent']} />
            </section>
          </div>
        </fieldset>
      </form>
      <LauncherHelp open={help} onClose={() => showHelp(false)} />
    </section>
  )
}

export default function SettingsPage() {
  const { data, error, refetch } = useData<Settings>('/settings')
  if (error) return <Problem error={error} retry={refetch} />
  return data ? <SettingsForm settings={data} /> : <Loading />
}
