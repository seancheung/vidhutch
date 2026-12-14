import {
  forwardRef,
  useEffect,
  useImperativeHandle,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from 'react'
import {
  BookmarkPlus,
  Camera,
  Check,
  Info,
  LoaderCircle,
  Maximize,
  Minimize,
  Pause,
  Play,
  RefreshCcw,
  VideoOff,
  Volume1,
  Volume2,
  VolumeX,
} from 'lucide-react'
import { DropdownMenu as Menu, Popover, Slider, Tooltip } from 'radix-ui'
import { create } from 'zustand'
import { persist } from 'zustand/middleware'
import { clock, resolutions, type Resolution, type Video } from '../api'
import { useI18n } from '../i18n'
import { Button } from '../ui'
import { Controller, initial, type PlayerHandle, type PlayerState } from './controller'
import { stream } from './media'
import en from './en.json'
import './player.css'

export type { PlayerHandle } from './controller'

const usePreferences = create(persist(() => ({ volume: 1, speed: 1 }), { name: 'vidhutch-player' }))
const label = (code: string) => (Object.hasOwn(en, 'player.' + code) ? 'player.' + code : 'player.generic')
type Props = {
  video: Video
  showTimelineMarkers: boolean
  defaultMuted: boolean
  defaultResolution: Resolution
  onAdd: (ms: number) => void
  onCapture?: (ms: number) => void
  onReady?: (ready: boolean) => void
  initialMs?: number
}
type Marker = Video['markers'][number]

function Hint({
  children,
  text,
  container,
}: {
  children: ReactNode
  text: string
  container: HTMLElement | null
}) {
  return (
    <Tooltip.Root>
      <Tooltip.Trigger asChild>{children}</Tooltip.Trigger>
      <Tooltip.Portal container={container}>
        <Tooltip.Content
          className="vh-pop vh-tip"
          sideOffset={8}
          collisionPadding={8}
          collisionBoundary={container ?? undefined}
        >
          {text}
        </Tooltip.Content>
      </Tooltip.Portal>
    </Tooltip.Root>
  )
}

function Tick({
  group,
  duration,
  container,
  seek,
}: {
  group: Marker[]
  duration: number
  container: HTMLElement | null
  seek: (ms: number) => void
}) {
  const { t } = useI18n()
  const first = group[0]
  const text =
    group.length === 1
      ? t('player.jump', { name: first.name, time: clock(first.position_ms, true) })
      : t('player.markersCount', { count: group.length })
  const tick = (
    <Button
      variant="bare"
      className="vh-tick"
      style={{ left: (100 * first.position_ms) / duration + '%' }}
      aria-label={text}
      onClick={group.length === 1 ? () => seek(first.position_ms) : undefined}
    />
  )
  if (group.length === 1)
    return (
      <Hint text={text} container={container}>
        {tick}
      </Hint>
    )
  return (
    <Menu.Root modal={false}>
      <Menu.Trigger asChild>{tick}</Menu.Trigger>
      <Menu.Portal container={container}>
        <Menu.Content
          className="vh-pop vh-menu"
          side="top"
          sideOffset={8}
          collisionPadding={12}
          collisionBoundary={container ?? undefined}
          aria-label={t('player.markers')}
        >
          {group.map((m) => (
            <Menu.Item key={m.id} className="vh-item" onSelect={() => seek(m.position_ms)}>
              <time>{clock(m.position_ms, true)}</time>
              {m.name}
            </Menu.Item>
          ))}
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  )
}

function Timeline({
  state,
  video,
  showMarkers,
  container,
  seek,
}: {
  state: PlayerState
  video: Video
  showMarkers: boolean
  container: HTMLElement | null
  seek: (n: number) => void
}) {
  const { t } = useI18n()
  const [preview, setPreview] = useState<number | null>(null)
  const [hover, setHover] = useState<number | null>(null)
  const [width, setWidth] = useState(700)
  const bar = useRef<HTMLDivElement>(null)
  const duration = video.duration_ms ?? 0
  useEffect(() => {
    if (!showMarkers) return
    const observer = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width))
    observer.observe(bar.current!)
    return () => observer.disconnect()
  }, [showMarkers])
  const groups: Marker[][] = []
  for (const m of showMarkers ? video.markers : []) {
    if (m.position_ms < 0 || m.position_ms >= duration) continue
    const last = groups.at(-1)
    if (last && (m.position_ms - last[0].position_ms) * width < 14 * duration) last.push(m)
    else groups.push([m])
  }
  const value = Math.min(preview ?? state.time, Math.max(duration - 1, 0))
  const hint = preview ?? hover
  return (
    <div className="vh-timeline" ref={bar}>
      <Slider.Root
        className="vh-slider"
        disabled={!duration || video.status === 'missing' || video.enabled === false}
        value={[value]}
        max={Math.max(1, duration - 1)}
        step={1}
        onPointerCancel={() => setPreview(null)}
        onPointerMove={(e) => {
          if (e.pointerType !== 'mouse' || !duration) return
          const rect = e.currentTarget.getBoundingClientRect()
          setHover(
            Math.max(
              0,
              Math.min(duration - 1, Math.round(((e.clientX - rect.left) * duration) / rect.width)),
            ),
          )
        }}
        onPointerLeave={() => setHover(null)}
        onValueChange={([v]) => setPreview(v)}
        onValueCommit={([v]) => {
          setPreview(null)
          seek(v)
        }}
      >
        <Slider.Track className="vh-track">
          {duration > 0 &&
            state.buffer.map(([from, to]) => (
              <span
                key={from}
                className="vh-buffer"
                style={{ left: (100 * from) / duration + '%', width: (100 * (to - from)) / duration + '%' }}
              />
            ))}
          <Slider.Range className="vh-progress" />
        </Slider.Track>
        <Slider.Thumb
          className="vh-thumb"
          onKeyDown={(e) => {
            if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
              e.preventDefault()
              seek(value + (e.key === 'ArrowRight' ? 5000 : -5000))
            }
          }}
          aria-label={t('player.timeline')}
          aria-valuetext={
            duration
              ? t('player.time', { current: clock(value, true), total: clock(duration) })
              : t('player.parse')
          }
        />
      </Slider.Root>
      {groups.map((g) => (
        <Tick key={g[0].id} group={g} duration={duration} seek={seek} container={container} />
      ))}
      <time
        className="vh-preview"
        aria-hidden="true"
        data-visible={hint != null}
        style={{ left: `clamp(52px, ${(100 * (hint ?? 0)) / (duration || 1)}%, 100% - 52px)` }}
      >
        {clock(hint ?? value, true)}
      </time>
    </div>
  )
}

function PlaybackMenu<T extends number>({
  container,
  label,
  values,
  value,
  format,
  onChange,
  disabled,
}: {
  container: HTMLElement | null
  label: string
  values: readonly T[]
  value: T
  format: (value: T, compact?: boolean) => string
  onChange: (value: T) => void
  disabled?: boolean
}) {
  return (
    <Menu.Root modal={false}>
      <Menu.Trigger asChild>
        <Button
          variant="bare"
          className="vh-icon vh-picker"
          aria-label={label}
          aria-description={format(value)}
          title={label}
          disabled={disabled}
        >
          {format(value, true)}
        </Button>
      </Menu.Trigger>
      <Menu.Portal container={container}>
        <Menu.Content
          side="top"
          align="end"
          sideOffset={8}
          collisionPadding={12}
          collisionBoundary={container ?? undefined}
          className="vh-pop vh-menu"
          aria-label={label}
        >
          <Menu.RadioGroup value={String(value)} onValueChange={(v) => onChange(Number(v) as T)}>
            {values.map((item) => (
              <Menu.RadioItem className="vh-item" key={item} value={String(item)}>
                {format(item)}
                <Menu.ItemIndicator>
                  <Check size={15} />
                </Menu.ItemIndicator>
              </Menu.RadioItem>
            ))}
          </Menu.RadioGroup>
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  )
}

function Details({
  video,
  state,
  container,
}: {
  video: Video
  state: PlayerState
  container: HTMLElement | null
}) {
  const { t } = useI18n()
  const s = state.session
  const input = stream(video, 'video')?.codec
  const audio = stream(video, 'audio')?.codec
  const output = s?.mode === 'video' ? 'h264' : input
  const codec = (from: string | undefined, to: string | undefined) =>
    from && to && from !== to ? from + ' → ' + to : from
  return (
    <Popover.Root>
      <Popover.Trigger asChild>
        <Button variant="bare" className="vh-icon" aria-label={t('player.info')} title={t('player.info')}>
          <Info />
        </Button>
      </Popover.Trigger>
      <Popover.Portal container={container}>
        <Popover.Content
          align="end"
          side="top"
          sideOffset={8}
          collisionPadding={12}
          collisionBoundary={container ?? undefined}
          className="vh-pop vh-info"
          aria-label={t('player.info')}
        >
          <strong>{t('player.info')}</strong>
          <dl>
            <dt>{t('player.route')}</dt>
            <dd>{t(label(s?.mode ?? 'waiting'))}</dd>
            {s && s.width > 0 && s.height > 0 && (
              <>
                <dt>{t('player.outputResolution')}</dt>
                <dd>
                  {s.width} × {s.height}
                </dd>
              </>
            )}
            {s && s.mode !== 'direct' && (
              <>
                <dt>{t('player.backend')}</dt>
                <dd>{t(label(s.backend))}</dd>
              </>
            )}
            {input && (
              <>
                <dt>{t('player.videoCodec')}</dt>
                <dd>{codec(input, output)}</dd>
              </>
            )}
            <dt>{t('player.audioCodec')}</dt>
            <dd>{codec(audio, s?.audio_codec) ?? t('player.silent')}</dd>
            {s && s.mode !== 'direct' && (
              <>
                <dt>{t('player.decoder')}</dt>
                <dd>{t(label(s.decoder))}</dd>
                <dt>{t('player.encoder')}</dt>
                <dd>{s.encoder === 'copy' ? t('player.copy') : s.encoder}</dd>
              </>
            )}
          </dl>
          {s?.fallback && <p>{t(label(s.fallback))}</p>}
          {state.notice && <p>{t(label(state.notice))}</p>}
          <strong>{t('player.shortcuts')}</strong>
          <p>{t('player.keys')}</p>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  )
}

export const VideoPlayer = forwardRef<PlayerHandle, Props>(function VideoPlayer(
  { video, showTimelineMarkers, defaultMuted, defaultResolution, onAdd, onCapture, onReady, initialMs },
  ref,
) {
  const { t, locale } = useI18n()
  const root = useRef<HTMLDivElement>(null)
  const element = useRef<HTMLVideoElement>(null)
  const player = useRef<Controller | null>(null)
  const [state, setState] = useState<PlayerState>({ ...initial, resolution: defaultResolution })
  const [hasFrame, setHasFrame] = useState(false)
  const [full, setFull] = useState(false)
  const [fullscreenError, setFullscreenError] = useState(false)
  const [idle, setIdle] = useState(false)
  const [showNotice, setShowNotice] = useState(false)
  const idleTimer = useRef<number | undefined>(undefined)
  const { volume, speed } = usePreferences()
  const [muted, setMuted] = useState(defaultMuted)
  const missing = video.status === 'missing' || video.enabled === false
  const notice = state.notice || state.session?.fallback || (!video.duration_ms ? 'parse' : '')
  const container = root.current
  const seek = (ms: number) => player.current?.seek(ms)
  const toggle = () => {
    if (!missing) player.current?.toggle()
  }
  const mute = () => {
    setMuted(!muted && volume > 0)
    if (!volume) usePreferences.setState({ volume: 0.8 })
  }
  const awake = () => {
    window.clearTimeout(idleTimer.current)
    setIdle(false)
    idleTimer.current = window.setTimeout(() => setIdle(true), 2600)
  }
  const fullscreen = async () => {
    try {
      setFullscreenError(false)
      if (document.fullscreenElement) await document.exitFullscreen()
      else await root.current?.requestFullscreen()
    } catch {
      setFullscreenError(true)
    }
  }
  const atCurrentTime = async (action: (ms: number) => void) => {
    if (state.seeking || missing || !video.duration_ms) return
    const position = player.current?.current() ?? 0
    if (document.fullscreenElement) await fullscreen()
    action(position)
  }
  useImperativeHandle(
    ref,
    () => ({
      seek,
      current: () => player.current?.current() ?? 0,
      suspend: () => player.current?.suspend(),
      resume: () => {
        if (!missing) player.current?.resume()
      },
    }),
    [missing],
  )
  useEffect(() => {
    const p = new Controller(element.current!, video, setState, defaultResolution)
    player.current = p
    setState({ ...initial, resolution: defaultResolution })
    const close = () => p.suspend()
    window.addEventListener('pagehide', close)
    return () => {
      window.removeEventListener('pagehide', close)
      window.clearTimeout(idleTimer.current)
      player.current = null
      p.destroy()
    }
  }, [video.id, video.source_version, missing])
  useEffect(() => {
    player.current?.refresh(video)
  }, [video])
  useEffect(() => {
    if (!missing && initialMs != null && initialMs >= 0 && initialMs < (video.duration_ms ?? 0))
      seek(initialMs)
  }, [video.id, initialMs, missing])
  useEffect(() => {
    onReady?.(!state.seeking)
  }, [state.seeking, onReady])
  useEffect(() => {
    const onChange = () => setFull(document.fullscreenElement === root.current)
    document.addEventListener('fullscreenchange', onChange)
    return () => document.removeEventListener('fullscreenchange', onChange)
  }, [])
  useEffect(() => {
    const el = element.current!
    el.volume = volume
    el.muted = muted
    el.defaultPlaybackRate = speed
    el.playbackRate = speed
  }, [volume, muted, speed, state.session?.id])
  useEffect(() => {
    if (!notice) return
    setShowNotice(true)
    const timer = window.setTimeout(() => setShowNotice(false), 5500)
    return () => window.clearTimeout(timer)
  }, [notice])
  useEffect(() => {
    if (state.playing) awake()
  }, [state.playing])
  const keydown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (
      e.nativeEvent.isComposing ||
      e.defaultPrevented ||
      e.ctrlKey ||
      e.altKey ||
      e.metaKey ||
      e.target !== e.currentTarget ||
      missing
    )
      return
    switch (e.key.toLowerCase()) {
      case ' ':
        toggle()
        break
      case 'arrowleft':
        seek((player.current?.current() ?? 0) - 5000)
        break
      case 'arrowright':
        seek((player.current?.current() ?? 0) + 5000)
        break
      case 'm':
        mute()
        break
      case 'f':
        void fullscreen()
        break
      case 'b':
        void atCurrentTime(onAdd)
        break
      default:
        return
    }
    e.preventDefault()
    awake()
  }
  const mutedNow = muted || volume === 0
  const pausable = state.playing || (state.seeking && state.playWhenReady)
  const action = t(pausable ? 'player.pause' : 'player.play')
  const speedLabel = (s: number) => s.toLocaleString(locale) + '×'
  return (
    <Tooltip.Provider delayDuration={350}>
      <div
        className="vh-player"
        tabIndex={0}
        role="region"
        ref={root}
        aria-label={t('player.player')}
        onKeyDown={keydown}
        onPointerMove={awake}
        onFocus={awake}
        data-idle={idle && state.playing && !state.loading}
      >
        <video
          ref={element}
          muted={muted}
          playsInline
          preload="none"
          aria-label={video.title}
          poster={video.thumbnail_url ?? undefined}
          data-poster={!!video.thumbnail_url && !hasFrame}
          onLoadedData={() => setHasFrame(true)}
          onEmptied={() => setHasFrame(false)}
        />
        <Button
          variant="bare"
          className="vh-screen"
          tabIndex={-1}
          aria-label={action}
          disabled={missing || !!state.error}
          onClick={() => {
            toggle()
            root.current?.focus()
            awake()
          }}
        >
          {!missing && !state.error && (
            <span className="vh-play" data-visible={!state.playing || state.loading}>
              {state.loading ? <LoaderCircle className="vh-spinner" /> : <Play fill="currentColor" />}
            </span>
          )}
        </Button>
        {(missing || state.error) && (
          <div className="vh-error" role="alert">
            <VideoOff size={26} />
            <span>{t(label(missing ? 'source_missing' : state.error), { limit: state.limit })}</span>
            {!missing && (
              <Button variant="primary" onClick={() => player.current?.resume()}>
                <RefreshCcw size={16} />
                {t('player.retry')}
              </Button>
            )}
          </div>
        )}
        <div
          role="status"
          className="vh-notice"
          data-visible={
            !missing && !state.error && (state.loading || fullscreenError || (!!notice && showNotice))
          }
        >
          {state.loading
            ? t('player.buffering')
            : fullscreenError
              ? t('player.fullscreenFailed')
              : notice
                ? t(label(notice))
                : ''}
        </div>
        <div className="vh-controls">
          <Timeline
            state={state}
            video={video}
            showMarkers={showTimelineMarkers}
            container={container}
            seek={seek}
          />
          <div className="vh-row">
            <Button
              variant="bare"
              className="vh-icon"
              disabled={missing}
              aria-label={action}
              title={action}
              onClick={() => {
                toggle()
                root.current?.focus()
              }}
            >
              {pausable ? <Pause fill="currentColor" /> : <Play fill="currentColor" />}
            </Button>
            <Button
              variant="bare"
              className="vh-icon"
              onClick={mute}
              aria-label={t(mutedNow ? 'player.unmuting' : 'player.muting')}
              title={t(mutedNow ? 'player.unmuting' : 'player.muting')}
            >
              {mutedNow ? <VolumeX /> : volume < 0.5 ? <Volume1 /> : <Volume2 />}
            </Button>
            <Slider.Root
              className="vh-slider vh-volume"
              value={[muted ? 0 : Math.round(volume * 100)]}
              max={100}
              step={1}
              onValueChange={([value]) => {
                setMuted(false)
                usePreferences.setState({ volume: value / 100 })
              }}
            >
              <Slider.Track className="vh-track">
                <Slider.Range className="vh-progress" />
              </Slider.Track>
              <Slider.Thumb
                className="vh-thumb"
                aria-label={t('player.volume')}
                aria-valuetext={(muted ? 0 : volume).toLocaleString(locale, { style: 'percent' })}
              />
            </Slider.Root>
            <span className="vh-time">
              {clock(state.time)} <span>/ {video.duration_ms ? clock(video.duration_ms) : '--:--'}</span>
            </span>
            <div className="vh-spacer" />
            <Hint container={container} text={t('player.adding')}>
              <Button
                variant="bare"
                className="vh-icon"
                disabled={missing || !video.duration_ms || state.seeking}
                aria-label={t('player.adding')}
                onClick={() => atCurrentTime(onAdd)}
              >
                <BookmarkPlus />
              </Button>
            </Hint>
            <Hint container={container} text={t('player.capture')}>
              <Button
                variant="bare"
                className="vh-icon"
                disabled={!onCapture || !state.session || state.seeking || !video.duration_ms}
                aria-label={t('player.capture')}
                onClick={() => onCapture && atCurrentTime(onCapture)}
              >
                <Camera />
              </Button>
            </Hint>
            <PlaybackMenu
              container={container}
              label={t('player.resolution')}
              values={resolutions}
              value={state.resolution}
              format={(limit, compact) =>
                limit ? limit + 'p' : t(compact ? 'player.original' : 'originalResolution')
              }
              onChange={(limit) => player.current?.setResolution(limit)}
              disabled={missing}
            />
            <PlaybackMenu
              container={container}
              label={t('player.speed')}
              values={[0.5, 0.75, 1, 1.25, 1.5, 1.75, 2]}
              value={speed}
              format={speedLabel}
              onChange={(speed) => usePreferences.setState({ speed })}
            />
            <Details video={video} state={state} container={container} />
            <Button
              variant="bare"
              className="vh-icon"
              aria-label={t(full ? 'player.exitFullscreen' : 'player.fullscreen')}
              title={t(full ? 'player.exitFullscreen' : 'player.fullscreen')}
              onClick={fullscreen}
            >
              {full ? <Minimize /> : <Maximize />}
            </Button>
          </div>
        </div>
      </div>
    </Tooltip.Provider>
  )
})
