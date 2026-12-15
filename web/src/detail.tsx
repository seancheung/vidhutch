import { useEffect, useState, useRef } from 'react'
import { useParams, useLocation, useNavigate, Link } from 'react-router-dom'
import {
  ArrowLeft,
  Bookmark,
  Ellipsis,
  ExternalLink,
  Image as ImageIcon,
  Images,
  MonitorPlay,
  Pencil,
  Plus,
  RefreshCw,
  Tags,
  TextCursorInput,
  Trash2,
  Upload,
  X,
  ZoomIn,
} from 'lucide-react'
import {
  type Video,
  type Marker,
  type Library,
  type Settings,
  type ThumbnailSettings,
  invalidThumbnailOffsets,
  useWrite,
  useData,
  pathOf,
  clock,
} from './api'
import { useI18n, usePrefs } from './i18n'
import { tagSearchURL } from './filters'
import { Button, Menu, MenuAction, Input, Modal, Favorite, Actions, Loading, Problem, Switch } from './ui'
import { VideoPlayer, type PlayerHandle } from './player'
import { type Intent, parseTime, externalURL } from './markers'
import { MissingActions } from './roots'
import { useDeleteMissing } from './libraries/DeleteMissing'
import { LauncherHelp } from './LauncherHelp'
import FilenameChanges from './libraries/FilenameChanges'
import { useThumbnailSettings } from './ThumbnailFields'
import { useThumbnailImage, useThumbnailPreview } from './ThumbnailPreview'

const suggestionLimit = 5
// Match the ASCII case folding of the database's NOCASE tag names.
const tagKey = (name: string) => name.replace(/[A-Z]/g, (letter) => letter.toLowerCase())

function Editor({ video, close }: { video: Video; close: () => void }) {
  const { t } = useI18n()
  const [snapshot] = useState(video)
  const [title, setTitle] = useState(video.title),
    [tags, setTags] = useState(video.tags),
    [input, type] = useState('')
  const selected = new Set(tags.map(tagKey))
  const query = new URLSearchParams({ q: input.trim(), limit: String(selected.size + suggestionLimit) })
  const suggestions = useData<{ id: number; name: string }[]>('/tags?' + query)
  const edit = useWrite(close)
  const withTag = (name: string) => (name && !selected.has(tagKey(name)) ? [...tags, name] : tags)
  const add = (v: string) => {
    setTags(withTag(v.trim()))
    type('')
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        edit.mutate({
          path: '/videos/' + video.id,
          method: 'PATCH',
          data: {
            revision: snapshot.updated_at,
            version: snapshot.source_version,
            title,
            tags: withTag(input.trim()),
          },
        })
      }}
    >
      <fieldset className="dialog-body">
        <label>
          {t('title')}
          <Input value={title} onChange={(e) => setTitle(e.target.value)} />
        </label>
        <p>{pathOf(snapshot)}</p>
        <label>
          {t('tags')}
          <Input
            placeholder={t('tagHelp')}
            value={input}
            onChange={(e) => type(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                e.preventDefault()
                add(input)
              }
            }}
          />
        </label>
        <div className="row flex-wrap">
          {input.trim() && (
            <Button className="chip" onClick={() => add(input)}>
              <Plus />
              {t('addTag')}
            </Button>
          )}
          {tags.map((v) => (
            <Button key={v} className="chip" onClick={() => setTags(tags.filter((x) => x !== v))}>
              {v}
              <X />
            </Button>
          ))}
        </div>
        <div className="row flex-wrap mt-3">
          {suggestions.data
            ?.filter((item) => !selected.has(tagKey(item.name)))
            .slice(0, suggestionLimit)
            .map((item) => (
              <Button
                key={item.id}
                variant="ghost"
                className="small max-w-full"
                onClick={() => add(item.name)}
              >
                <Plus />
                <span className="truncate" title={item.name}>
                  {item.name}
                </span>
              </Button>
            ))}
        </div>
      </fieldset>
      <div className="editor-footer">
        <Actions
          save={t('save')}
          disabled={!title.trim() || edit.isPending}
          error={edit.error}
          close={close}
        />
      </div>
    </form>
  )
}

type GenerateProps = {
  video: Video
  submit: (settings: ThumbnailSettings) => void
  disabled: boolean
  error: Error | null
  close: () => void
}

function GenerateThumbnail(props: GenerateProps) {
  const [initial, setInitial] = useState<ThumbnailSettings>()
  const library = useData<Library>('/libraries/' + props.video.library_id, !initial)
  // Wait for fresh defaults when reopening, then keep this task's draft through later refreshes.
  useEffect(() => {
    if (!initial && library.data && !library.isFetching && !library.error)
      setInitial(library.data.thumbnail_settings)
  }, [initial, library.data, library.isFetching, library.error])
  if (props.video.thumbnail_mode === 'disabled' || library.data?.thumbnail_mode === 'disabled')
    return <Problem error={new Error('thumbnail_generation_disabled')} />
  if (!initial) return library.error ? <Problem error={library.error} retry={library.refetch} /> : <Loading />
  return <ThumbnailForm {...props} initial={initial} />
}

function ThumbnailForm({
  video,
  initial,
  submit,
  disabled,
  error,
  close,
}: GenerateProps & { initial: ThumbnailSettings }) {
  const { t } = useI18n()
  const { fields, settings, valid } = useThumbnailSettings(initial)
  const outside = valid && invalidThumbnailOffsets(settings, video.duration_ms)
  return (
    <form
      noValidate
      onSubmit={(event) => {
        event.preventDefault()
        if (valid && !outside && !disabled) submit(settings)
      }}
    >
      <p className="mb-4">{t('generateThumbnailHint')}</p>
      {fields}
      <Actions
        save={t('generateThumbnail')}
        disabled={disabled || !valid || outside}
        error={outside ? new Error('invalid_offsets') : error}
        close={close}
      />
    </form>
  )
}

const metadataActions = [
  ['editVideo', Pencil],
  ['extractTitle', TextCursorInput],
  ['extractTags', Tags],
] as const
type MetadataAction = (typeof metadataActions)[number][0]

function useVideoActions(video: Video, blocked: boolean) {
  const { t } = useI18n()
  const { image, thumbnail } = useThumbnailImage(video, 'detail')
  const preview = useThumbnailPreview()
  const input = useRef<HTMLInputElement>(null)
  const [metadata, setMetadata] = useState<{ mode: MetadataAction; open: boolean }>({
    mode: 'editVideo',
    open: false,
  })
  const closeMetadata = () => setMetadata((current) => ({ ...current, open: false }))
  const [task, setTask] = useState<{ kind: 'reprobe' | 'generate' } | { kind: 'capture'; frame: number }>()
  const [badUpload, setBadUpload] = useState(false)
  const path = '/videos/' + video.id
  const close = () => setTask(undefined)
  const change = useWrite<{ id: number } | null>(close)
  const probeDisabled = blocked || change.isPending
  const disabled = probeDisabled || video.status !== 'ready'
  const frame = task?.kind === 'capture' ? task.frame : null
  const reset = () => {
    setBadUpload(false)
    change.reset()
  }

  const menu = (
    <Menu
      trigger={
        <Button className="icon" aria-label={t('more')} title={t('more')}>
          <Ellipsis />
        </Button>
      }
    >
      {metadataActions.map(([mode, Icon]) => (
        <MenuAction
          key={mode}
          disabled={mode === 'extractTags' && !video.tag_extraction_configured}
          onSelect={() => setMetadata({ mode, open: true })}
        >
          <Icon />
          {t(mode)}
        </MenuAction>
      ))}
      <MenuAction
        disabled={probeDisabled}
        onSelect={() => {
          reset()
          setTask({ kind: 'reprobe' })
        }}
      >
        <RefreshCw />
        {t('regenerate')}
      </MenuAction>
      <MenuAction disabled={!thumbnail} onSelect={() => thumbnail && preview.show(thumbnail)}>
        <ZoomIn />
        {t('viewThumbnail')}
      </MenuAction>
      <MenuAction
        disabled={disabled || video.thumbnail_mode === 'disabled'}
        onSelect={() => {
          reset()
          setTask({ kind: 'generate' })
        }}
      >
        <Images />
        {t('generateThumbnail')}
      </MenuAction>
      <MenuAction disabled={change.isPending} onSelect={() => input.current?.click()}>
        <Upload />
        {t('uploadThumbnail')}
      </MenuAction>
    </Menu>
  )
  const dialogs = (
    <>
      {image}
      {preview.dialog}
      <input
        ref={input}
        type="file"
        hidden
        accept="image/jpeg,image/png,image/webp"
        aria-label={t('uploadThumbnail')}
        onChange={(event) => {
          const file = event.currentTarget.files?.[0]
          event.currentTarget.value = ''
          if (!file || change.isPending) return
          reset()
          if (!file.size || file.size > 10 * 1024 * 1024) {
            setBadUpload(true)
            return
          }
          change.mutate({ path: path + '/thumbnail', method: 'PUT', data: file })
        }}
      />
      <Modal
        editor={metadata.mode === 'editVideo'}
        wide={metadata.mode !== 'editVideo'}
        title={t(metadata.mode)}
        open={metadata.open}
        onClose={closeMetadata}
      >
        {metadata.mode === 'editVideo' ? (
          <Editor video={video} close={closeMetadata} />
        ) : (
          <FilenameChanges
            key={metadata.mode + video.id}
            video={video.id}
            mode={metadata.mode}
            close={closeMetadata}
          />
        )}
      </Modal>
      <Modal title={t('regenerate')} open={task?.kind === 'reprobe'} onClose={close}>
        <form
          onSubmit={(event) => {
            event.preventDefault()
            if (!probeDisabled && task?.kind === 'reprobe') change.mutate({ path: path + '/reprobe' })
          }}
        >
          <p>{t('reprobeHint', { title: video.title })}</p>
          <Actions save={t('regenerate')} disabled={probeDisabled} error={change.error} close={close} />
        </form>
      </Modal>
      <Modal title={t('generateThumbnail')} open={task?.kind === 'generate'} onClose={close}>
        <GenerateThumbnail
          key={video.library_id}
          video={video}
          submit={(settings) => change.mutate({ path: path + '/thumbnail', data: { settings } })}
          disabled={disabled}
          close={close}
          error={change.error}
        />
      </Modal>
      <Modal title={t('player.capture')} open={frame !== null} onClose={close}>
        <form
          onSubmit={(event) => {
            event.preventDefault()
            if (!disabled && frame !== null)
              change.mutate({ path: path + '/thumbnail', data: { position_ms: frame } })
          }}
        >
          <p>{t('player.captureHint', { time: clock(frame, true) })}</p>
          <Actions save={t('player.useFrame')} disabled={disabled} error={change.error} close={close} />
        </form>
      </Modal>
      {!task && <Problem error={badUpload ? new Error('invalid_thumbnail') : change.error} />}
      {change.isSuccess && (
        <div role="status" className="notice">
          {change.data ? (
            <Link className="accent" to={'/tasks?tab=queue&id=' + change.data.id}>
              {t('viewJob', { id: change.data.id })}
            </Link>
          ) : (
            t('thumbnailUploaded')
          )}
          <Button variant="ghost" className="icon small ml-auto" aria-label={t('close')} onClick={reset}>
            <X />
          </Button>
        </div>
      )}
    </>
  )
  const capture = (ms: number) => {
    if (disabled) return
    reset()
    setTask({ kind: 'capture', frame: ms })
  }
  return { menu, dialogs, capture: disabled ? undefined : capture }
}

function MarkerThumbnail({ src }: { src: string | null }) {
  const [broken, setBroken] = useState(false)
  return (
    <span className="marker-thumbnail" aria-hidden="true">
      {src && !broken ? (
        <img src={src} loading="lazy" alt="" onError={() => setBroken(true)} />
      ) : (
        <ImageIcon size={18} />
      )}
    </span>
  )
}

function DetailContent({
  video: v,
  settings,
  onDelete,
}: {
  video: Video
  settings: Settings
  onDelete: () => void
}) {
  const { t, size, date } = useI18n(),
    loc = useLocation(),
    go = useNavigate()
  const [version, accept] = useState(v.source_version),
    changed = version !== v.source_version
  const [ready, setReady] = useState(true),
    player = useRef<PlayerHandle>(null)
  const pref = usePrefs()
  const [help, showHelp] = useState(false),
    [request, setRequest] = useState<Intent>()
  const [mode, open] = useState(''),
    [name, rename] = useState(''),
    [time, setTime] = useState(''),
    [generateThumbnail, setGenerateThumbnail] = useState(false),
    [target, choose] = useState<Marker>()
  const [snapshot, remember] = useState(version)
  const action = useWrite(() => open(''))
  const mid = new URLSearchParams(loc.search).get('marker'),
    deep = v.markers.find((m) => String(m.id) === mid)
  const missing = v.status === 'missing',
    blocked = missing || !v.enabled || !v.available || changed
  const videoActions = useVideoActions(v, blocked)
  const valid = (m: Marker) => !!v.duration_ms && m.position_ms >= 0 && m.position_ms < v.duration_ms
  const position = parseTime(time)
  const timeValid = position >= 0 && (target?.position_ms === position || position < (v.duration_ms || 0))
  const defaultName = `Marker ${v.markers.length + 1}`
  function editor(mode: string, ms: number, m?: Marker) {
    choose(m)
    remember(v.source_version)
    rename(m?.name ?? defaultName)
    setGenerateThumbnail(settings['player.generate_marker_thumbnails'])
    setTime(clock(ms, true))
    action.reset()
    open(mode)
  }
  function launch(intent: Intent, http = false) {
    if (blocked) return
    player.current?.suspend()
    pref.update({ player: intent.player })
    setRequest(intent)
    window.location.assign(externalURL(v.id, intent, http))
  }
  const players: Intent['player'][] = pref.player === 'vlc' ? ['vlc', 'mpv'] : ['mpv', 'vlc']
  const external = (marker?: Marker) => (
    <Menu
      trigger={
        marker ? (
          <Button
            aria-label={t('openExternal') + ' · ' + marker.name}
            className="icon small"
            variant="ghost"
            disabled={!valid(marker) || blocked}
          >
            <ExternalLink />
          </Button>
        ) : (
          <Button
            variant="primary"
            className="icon"
            aria-label={t('openExternal')}
            title={t('openExternal')}
            disabled={blocked}
          >
            <MonitorPlay />
          </Button>
        )
      }
    >
      {players.map((p) => (
        <div key={p}>
          <MenuAction
            disabled={!marker && !ready}
            onSelect={() =>
              launch({
                player: p,
                point: marker ? { marker_id: marker.id } : { start_ms: player.current?.current() || 0 },
              })
            }
          >
            {t(p)} · {t(marker ? 'fromMarker' : 'current')}
          </MenuAction>
          {!marker && (
            <MenuAction onSelect={() => launch({ player: p, point: { start_ms: 0 } })}>
              {t(p)} · {t('fromStart')}
            </MenuAction>
          )}
          <MenuAction
            disabled={!marker && !ready}
            onSelect={() =>
              launch(
                {
                  player: p,
                  point: marker ? { marker_id: marker.id } : { start_ms: player.current?.current() || 0 },
                },
                true,
              )
            }
          >
            {t(p)} · {t('http')}
          </MenuAction>
          <div className="separator" />
        </div>
      ))}
      <MenuAction onSelect={() => showHelp(true)}>{t('trouble')}</MenuAction>
    </Menu>
  )
  return (
    <section className="page detail">
      <header className="heading">
        <Button
          variant="ghost"
          className="icon"
          aria-label={t('back')}
          onClick={() => (loc.state?.from ? go(-1) : go('/'))}
        >
          <ArrowLeft />
        </Button>
        <h1 title={v.title} className="truncate flex-1">
          {v.title}
        </h1>
        <Favorite video={v} />
        {videoActions.menu}
        {external()}
      </header>
      {videoActions.dialogs}
      {changed && (
        <div className="notice warning">
          {t('sourceChanged')}
          <Button
            onClick={() => {
              setRequest(undefined)
              accept(v.source_version)
            }}
          >
            {t('refresh')}
          </Button>
        </div>
      )}
      {missing && (
        <div className="notice warning flex-wrap">
          {t('missing')}
          <MissingActions video={v} onDelete={onDelete} />
        </div>
      )}
      {(!v.enabled || !v.available) && (
        <div className="notice warning">
          {t(!v.enabled ? 'off' : 'error.root_unavailable')}
          <Link className="accent" to="/libraries">
            {t('libraries')}
          </Link>
        </div>
      )}
      {mid !== null && (!deep || !valid(deep)) && (
        <Problem error={new Error(deep ? 'out_of_range' : 'invalid_marker')} />
      )}
      {request && (
        <div className="notice flex-wrap">
          {t('requested', { player: t(request.player) })}
          <Button
            onClick={() => {
              player.current?.resume()
              setRequest(undefined)
            }}
            disabled={blocked}
          >
            {t('continue')}
          </Button>
          <Button disabled={blocked} onClick={() => launch(request, true)}>
            {t('http')}
          </Button>
          <Button variant="ghost" onClick={() => showHelp(true)}>
            {t('trouble')}
          </Button>
        </div>
      )}
      <LauncherHelp open={help} onClose={() => showHelp(false)} />
      <div className="play-layout">
        {!changed && v.enabled && v.available ? (
          <VideoPlayer
            ref={player}
            video={v}
            showTimelineMarkers={settings['player.show_timeline_markers']}
            defaultMuted={settings['player.default_muted']}
            defaultResolution={settings['transcode.max_resolution']}
            initialMs={deep && valid(deep) ? deep.position_ms : undefined}
            onAdd={(ms) => editor('addMarker', ms)}
            onCapture={videoActions.capture}
            onReady={setReady}
          />
        ) : (
          <div />
        )}
        <div className="panel marker-panel">
          <div className="row">
            <h2>{t('markers')}</h2>
            <span className="badge">{v.markers.length}</span>
            <Button
              className="ml-auto small"
              disabled={blocked || !ready || !v.duration_ms}
              onClick={() => editor('addMarker', player.current?.current() || 0)}
            >
              <Plus />
              {t('addMarker')}
            </Button>
          </div>
          <div className="marker-list">
            {!v.markers.length && (
              <div className="blank">
                <Bookmark size={25} />
                <strong>{t('noMarkers')}</strong>
                <p>{t('markerTip')}</p>
              </div>
            )}
            {v.markers.map((m) => (
              <div key={m.id} className="marker">
                <Button
                  variant="ghost"
                  className="jump"
                  disabled={!valid(m) || blocked}
                  aria-label={t('jump', { name: m.name })}
                  onClick={() => player.current?.seek(m.position_ms)}
                >
                  <MarkerThumbnail key={m.thumbnail_url} src={m.thumbnail_url} />
                  <span className="grid gap-0.5">
                    <time>{clock(m.position_ms, true)}</time>
                    <span>{m.name}</span>
                    {!valid(m) && <small className="warning">{t('error.out_of_range')}</small>}
                  </span>
                </Button>
                {external(m)}
                <Menu
                  trigger={
                    <Button variant="ghost" className="icon small" aria-label={t('more') + ' · ' + m.name}>
                      <Ellipsis />
                    </Button>
                  }
                >
                  <MenuAction onSelect={() => editor('editMarker', m.position_ms, m)}>
                    <Pencil />
                    {t('editMarker')}
                  </MenuAction>
                  <MenuAction onSelect={() => editor('deleteMarker', m.position_ms, m)}>
                    <Trash2 />
                    {t('deleteMarker')}
                  </MenuAction>
                </Menu>
              </div>
            ))}
          </div>
        </div>
      </div>
      <Modal title={t(mode || 'markers')} open={!!mode} onClose={() => open('')}>
        <form
          onSubmit={(e) => {
            e.preventDefault()
            const remove = mode === 'deleteMarker'
            action.mutate({
              path: '/videos/' + v.id + '/markers' + (target ? '/' + target.id : ''),
              method: remove ? 'DELETE' : target ? 'PATCH' : 'POST',
              data: {
                version: snapshot,
                revision: target?.updated_at,
                name: remove ? undefined : name,
                position_ms: remove ? undefined : position,
                generate_thumbnail: target ? undefined : generateThumbnail,
              },
            })
          }}
        >
          {mode === 'deleteMarker' ? (
            <p>{t('confirmDelete', { name })}</p>
          ) : (
            <>
              <label>
                {t('name')}
                <Input
                  value={name}
                  onFocus={(e) => {
                    if (!target && name === defaultName) e.currentTarget.select()
                  }}
                  onChange={(e) => rename(e.target.value)}
                />
              </label>
              <label>
                {t('markerTime')}
                <Input value={time} onChange={(e) => setTime(e.target.value)} />
              </label>
              {!timeValid && <p className="warning">{t('error.out_of_range')}</p>}
              {!target && (
                <div className="setting">
                  <span>{t('generateThumbnail')}</span>
                  <Switch
                    label={t('generateThumbnail')}
                    checked={generateThumbnail}
                    onChange={setGenerateThumbnail}
                  />
                </div>
              )}
            </>
          )}
          <Actions
            danger={mode === 'deleteMarker'}
            save={t(mode === 'deleteMarker' ? 'delete' : 'save')}
            disabled={action.isPending || (mode !== 'deleteMarker' && (!name.trim() || !timeValid))}
            error={action.error}
            close={() => open('')}
          />
        </form>
      </Modal>
      <div className="panel">
        <div className="row flex-wrap">
          <h2>{t('metadata')}</h2>
          {v.tags.map((tag) => (
            <Link to={tagSearchURL(tag)} className="badge hover:underline" key={tag}>
              {tag}
            </Link>
          ))}
        </div>
        <dl>
          {(
            [
              ['status', t(v.status)],
              ['original', v.filename],
              ['path', pathOf(v)],
              ['size', size(v.size_bytes)],
              ['modified', date(v.modified_at)],
              ['duration', clock(v.duration_ms, true)],
              ['resolution', v.width ? v.width + ' × ' + v.height : '—'],
              ['container', v.container_format || '—'],
              [
                'player.videoCodec',
                v.streams
                  .filter((s) => s.type === 'video')
                  .map((s) => [s.codec, s.profile, s.pixel_format, s.frame_rate].filter(Boolean).join(' · '))
                  .join(', ') || '—',
              ],
              [
                'player.audioCodec',
                v.streams
                  .filter((s) => s.type === 'audio')
                  .map((s) => [s.codec, s.language, s.channels].filter(Boolean).join(' · '))
                  .join(', ') || '—',
              ],
            ] as const
          ).map(([key, val]) => (
            <div key={key}>
              <dt>{t(key)}</dt>
              <dd>{val}</dd>
            </div>
          ))}
        </dl>
      </div>
    </section>
  )
}
export default function Detail() {
  const { id } = useParams()
  const loc = useLocation()
  const go = useNavigate()
  const remove = useDeleteMissing<Video>(() => go(loc.state?.from || '/libraries', { replace: true }))
  // Don't refetch a deleted video while the library counts are refreshing.
  const query = useData<Video>('/videos/' + id, !remove.video)
  const video = remove.video ?? query.data
  const settings = useData<Settings>('/settings')
  if (query.error && !video) return <Problem error={query.error} retry={() => void query.refetch()} />
  if (settings.error && !settings.data) return <Problem error={settings.error} retry={settings.refetch} />
  if (!video || !settings.data) return <Loading />
  return (
    <>
      <DetailContent
        key={video.id}
        video={video}
        settings={settings.data}
        onDelete={() => remove.request(video)}
      />
      {remove.dialog}
    </>
  )
}
