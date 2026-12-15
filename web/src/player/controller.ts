import type Hls from 'hls.js'
import type { Resolution, Video } from '../api'
import {
  capabilities,
  fallback,
  nativeHls,
  toMediaSec,
  toSourceMs,
  type Anchor,
  type Capabilities,
} from './media'

const endpoint = '/api/playback/sessions'
export type Session = {
  id: string
  state: 'starting' | 'ready' | 'failed'
  mode: 'direct' | 'remux' | 'audio' | 'video'
  width: number
  height: number
  backend: string
  decoder: string
  encoder: string
  audio_codec: string
  error: string
  fallback: string
  source_anchor_ms: number
  url: string
}

export type PlayerState = {
  time: number
  resolution: Resolution
  playing: boolean
  loading: boolean
  seeking: boolean
  playWhenReady: boolean
  notice: string
  error: string
  limit: number
  session?: Session
  buffer: [number, number][]
}

export const initial: PlayerState = {
  time: 0,
  resolution: 0,
  session: undefined,
  playing: false,
  loading: false,
  seeking: false,
  playWhenReady: false,
  notice: '',
  error: '',
  limit: 1,
  buffer: [],
}

export type PlayerHandle = {
  current(): number
  seek(ms: number): void
  suspend(): void
  resume(): void
}

class PlaybackError extends Error {
  limit: number
  constructor(code: string, limit = 1) {
    super(code)
    this.limit = limit
  }
}

async function request(url: string, data?: object, signal?: AbortSignal): Promise<Session> {
  const response = await fetch(url, {
    method: data ? 'POST' : 'GET',
    ...(data && { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data) }),
    signal: signal ?? AbortSignal.timeout(15000),
  })
  const result = await response.json()
  if (!response.ok) throw new PlaybackError(result.code ?? 'network', result.limit)
  if (result.state === 'failed') throw new PlaybackError(result.error)
  return result
}

async function release(session: Session) {
  try {
    await fetch(endpoint + '/' + session.id, {
      method: 'DELETE',
      keepalive: true,
      signal: AbortSignal.timeout(5000),
    })
  } catch {
    /* The server's idle timeout also clears disconnected clients. */
  }
}

function contains(ranges: TimeRanges, seconds: number) {
  for (let i = 0; i < ranges.length; i++)
    if (ranges.start(i) <= seconds && seconds < ranges.end(i)) return true
  return false
}

// Each source owns one controller. Locale, marker edits, and UI preferences
// can render independently without reconnecting the media element.
export class Controller implements PlayerHandle {
  private readonly el: HTMLVideoElement
  private video: Video
  private readonly update: (state: PlayerState) => void
  private state = initial
  private anchor: Anchor = { sourceAnchorMs: 0, mediaAnchorSec: 0 }
  private epoch = 0
  private queue = Promise.resolve()
  private abort?: AbortController
  private heartbeat?: number
  private deadline?: number
  private idle?: number
  private session?: Session
  private path?: Capabilities
  private hls?: Hls
  private desired = false
  private calibrated = false
  private fragmentReady = false
  private retryNetwork = false
  private destroyed = false
  private finished = false

  constructor(
    el: HTMLVideoElement,
    video: Video,
    update: (state: PlayerState) => void,
    private resolution: Resolution = 0,
  ) {
    this.el = el
    this.video = video
    this.update = update
  }

  refresh(video: Video) {
    // A probe or metadata edit for this source must not reset playback.
    this.video = video
  }

  private emit(change: Partial<PlayerState>) {
    if (this.destroyed) return
    this.state = { ...this.state, ...change, resolution: this.resolution, playWhenReady: this.desired }
    this.update(this.state)
  }
  private clamp(ms: number) {
    return Math.max(0, Math.min(Math.round(ms), (this.video.duration_ms ?? Number.MAX_SAFE_INTEGER) - 1))
  }
  current() {
    if (this.state.seeking || !this.calibrated || this.el.error) return this.state.time
    return this.clamp(toSourceMs(this.el.currentTime, this.anchor))
  }
  setResolution(resolution: Resolution) {
    if (this.destroyed || resolution === this.resolution) return
    this.resolution = resolution
    // Raising the limit can make direct playback available again.
    this.path = undefined
    this.retryNetwork = false
    if (this.session || this.state.seeking || this.state.error) this.open(this.current(), undefined, '')
    else this.emit({})
  }
  suspend() {
    const time = this.current()
    this.desired = false
    this.detach()
    this.emit({ ...initial, time })
  }
  destroy() {
    this.destroyed = true
    this.detach()
  }
  resume() {
    if (this.destroyed) return
    window.clearTimeout(this.idle)
    this.desired = true
    if (this.state.seeking) {
      this.emit({})
      return
    }
    if (!this.session || this.el.ended) {
      this.retryNetwork = false
      this.open(this.finished || this.el.ended ? 0 : this.state.time, this.path)
    } else {
      this.play()
    }
  }
  toggle() {
    if (!this.desired) {
      this.resume()
      return
    }
    this.desired = false
    this.el.pause()
    if (this.state.seeking) this.emit({})
    else this.scheduleIdle()
  }
  seek(ms: number) {
    if (this.destroyed || !this.video.duration_ms || !Number.isFinite(ms)) return
    const target = this.clamp(ms)
    const second = toMediaSec(target, this.anchor)
    const playlist = this.hls?.latestLevelDetails
    const inPlaylist = playlist && second >= playlist.fragmentStart && second < playlist.edge
    const seekable =
      this.calibrated &&
      (this.session?.mode === 'direct' ||
        (contains(this.el.seekable, second) &&
          (!this.hls || contains(this.el.buffered, second) || inPlaylist)))
    window.clearTimeout(this.idle)
    if (seekable) {
      this.emit({ time: target, seeking: true, loading: true, notice: '' })
      this.awaitFrame(this.epoch)
      this.position()
    } else {
      this.open(target, this.path)
    }
  }
  private detach() {
    this.epoch++
    this.abort?.abort()
    window.clearInterval(this.heartbeat)
    window.clearTimeout(this.deadline)
    window.clearTimeout(this.idle)
    this.el.pause()
    this.hls?.destroy()
    this.hls = undefined
    this.calibrated = false
    this.fragmentReady = false
    if (this.el.hasAttribute('src')) {
      this.el.removeAttribute('src')
      this.el.load()
    }
    const old = this.session
    this.session = undefined
    if (old) this.queue = this.queue.then(() => release(old))
  }

  private open(ms: number, path?: Capabilities, notice = this.state.notice) {
    this.detach()
    this.finished = false
    const epoch = this.epoch
    this.abort = new AbortController()
    const { signal } = this.abort
    this.emit({ ...initial, time: ms, seeking: true, loading: true, notice })
    // Serialize creation and deletion. If a seek supersedes an in-flight
    // POST, read its id and release it before requesting another encoder.
    this.queue = this.queue
      .then(async () => {
        if (signal.aborted) return
        const route = path ?? (await capabilities(this.video, this.el))
        if (signal.aborted) return
        this.path = route
        let s = await request(endpoint, {
          video_id: this.video.id,
          source_version: this.video.source_version,
          start_ms: ms,
          max_resolution: this.resolution,
          ...route,
        })
        if (signal.aborted) return release(s)
        this.session = s
        this.emit({ session: s })
        // A resolution limit can turn an otherwise direct file into an HLS stream.
        if (s.mode === 'video') this.path = { ...route, direct: false, copy_video: false }
        const HlsClass = s.mode === 'direct' || nativeHls(this.el) ? null : (await import('hls.js')).default
        if (signal.aborted) return
        if (HlsClass && !HlsClass.isSupported()) throw new PlaybackError('unsupported')
        const url = endpoint + '/' + s.id
        this.heartbeat = window.setInterval(() => {
          request(url + '/heartbeat', { position_ms: this.current() }).catch((error) => {
            if (!signal.aborted) this.reject(error)
          })
        }, 5000)
        while (s.state === 'starting') {
          await new Promise((resolve) => setTimeout(resolve, 200))
          if (signal.aborted) return
          s = await request(url, undefined, AbortSignal.any([signal, AbortSignal.timeout(15000)]))
        }
        if (signal.aborted) return
        this.session = s
        this.emit({ session: s })
        this.anchor = { sourceAnchorMs: s.source_anchor_ms, mediaAnchorSec: 0 }
        this.listen(signal)
        this.awaitFrame(epoch)
        if (!HlsClass) {
          this.el.src = s.url
          this.el.load()
        } else {
          const hls = new HlsClass({
            startPosition: Math.max(0, toMediaSec(ms, this.anchor)),
            lowLatencyMode: false,
            backBufferLength: 30,
            maxBufferLength: 20,
            liveSyncDurationCount: 90,
            liveMaxLatencyDurationCount: Infinity,
          })
          this.hls = hls
          hls.on(HlsClass.Events.FRAG_BUFFERED, (_, data) => {
            if (signal.aborted || this.fragmentReady || data.frag.sn === 'initSegment') return
            const pts = data.frag.elementaryStreams.video?.startPTS ?? data.frag.startPTS
            this.anchor.mediaAnchorSec = pts == null ? 0 : pts - data.frag.start
            this.fragmentReady = true
            this.calibrate()
          })
          hls.on(HlsClass.Events.ERROR, (_, data) => {
            if (signal.aborted || !data.fatal) return
            this.reject(
              new PlaybackError(
                data.type === HlsClass.ErrorTypes.NETWORK_ERROR ? 'network' : 'decode_failed',
              ),
            )
          })
          hls.attachMedia(this.el)
          hls.loadSource(s.url)
        }
      })
      .catch((error) => {
        if (!signal.aborted) this.reject(error)
      })
  }

  private reject(error: unknown) {
    const code = error instanceof PlaybackError ? error.message : 'network'
    const time = this.current()
    if (code === 'network' && !this.retryNetwork) {
      this.retryNetwork = true
      this.open(time, this.path, 'reconnecting')
      return
    }
    if (this.path && ['decode_failed', 'format_failed', 'transcode_failed'].includes(code)) {
      const next = fallback(this.path, code === 'decode_failed')
      if (next) {
        this.open(time, next, 'compatibility')
        return
      }
    }
    this.desired = false
    this.path = undefined
    this.detach()
    this.emit({ ...initial, error: code, time, limit: error instanceof PlaybackError ? error.limit : 1 })
  }

  private listen(signal: AbortSignal) {
    const el = this.el
    const on = (name: keyof HTMLMediaElementEventMap, callback: () => void) =>
      el.addEventListener(name, callback, { signal })
    on('error', () => {
      if (!el.error || el.error.code === 1) return
      this.reject(
        new PlaybackError(
          el.error.code === 2 ? 'network' : el.error.code === 3 ? 'decode_failed' : 'format_failed',
        ),
      )
    })
    on('loadedmetadata', () => this.calibrate())
    on('seeked', () => this.settle())
    on('canplay', () => {
      if (this.state.seeking) this.settle()
      else this.emit({ loading: false })
    })
    on('waiting', () => this.emit({ loading: true }))
    // Browser media controls can play or pause without calling toggle().
    // Ignore delayed events if the element has already switched direction.
    const started = (playing: boolean) => {
      if (el.paused) return
      window.clearTimeout(this.idle)
      this.desired = true
      this.emit(playing ? { playing: true, loading: false } : {})
    }
    on('play', () => started(false))
    on('playing', () => started(true))
    on('pause', () => {
      // A pause queued while detaching the old source may reach a new one.
      if (!this.calibrated || !el.paused || el.ended) return
      if (this.desired && !this.state.seeking) this.scheduleIdle()
      this.desired = false
      this.emit({ playing: false, loading: this.state.seeking })
    })
    on('ended', () => {
      this.finished = true
      this.suspend()
    })
    on('timeupdate', () => {
      if (!this.state.seeking && this.calibrated && !el.error) {
        this.emit({ time: this.current() })
      }
    })
    on('progress', () => this.buffer())
  }

  private calibrate() {
    // MSE may emit FRAG_BUFFERED before the browser has a seekable media
    // timeline. A currentTime assignment in HAVE_NOTHING is otherwise lost.
    if (this.calibrated || this.el.readyState < 1 || (this.hls && !this.fragmentReady)) return
    if (!this.hls && this.session?.mode !== 'direct' && this.el.seekable.length) {
      this.anchor.mediaAnchorSec = this.el.seekable.start(0)
    }
    this.calibrated = true
    this.position()
  }
  private position() {
    const target = toMediaSec(this.state.time, this.anchor)
    if (Math.abs(target - this.el.currentTime) > 0.001) {
      this.el.currentTime = Math.max(0, target)
    }
    this.settle()
  }
  private settle() {
    const el = this.el
    if (!this.calibrated || !this.state.seeking || el.seeking || el.readyState < 2) return
    window.clearTimeout(this.deadline)
    this.emit({ seeking: false, loading: false })
    this.buffer()
    if (this.desired) this.play()
    else this.scheduleIdle()
  }
  private buffer() {
    if (!this.calibrated) return
    const b = this.el.buffered,
      buffer: [number, number][] = []
    for (let i = 0; i < b.length; i++) {
      buffer.push([
        this.clamp(toSourceMs(b.start(i), this.anchor)),
        this.clamp(toSourceMs(b.end(i), this.anchor)),
      ])
    }
    this.emit({ buffer })
  }
  private awaitFrame(epoch: number) {
    window.clearTimeout(this.deadline)
    this.deadline = window.setTimeout(() => {
      if (this.epoch === epoch && this.state.seeking) this.reject(new PlaybackError('format_failed'))
    }, 30000)
  }
  private scheduleIdle() {
    window.clearTimeout(this.idle)
    this.idle = window.setTimeout(() => {
      if (!this.desired) this.suspend()
    }, 120000)
  }
  private play() {
    const epoch = this.epoch
    void this.el.play().catch((error) => {
      if (epoch !== this.epoch || error.name === 'AbortError') return
      if (error.name === 'NotAllowedError') {
        this.desired = false
        this.emit({ notice: 'autoplay' })
        this.scheduleIdle()
      } else if (!this.el.error) this.reject(new PlaybackError('format_failed'))
    })
  }
}
