import { afterEach, expect, it, vi } from 'vitest'
import { clock, type Video } from '../api'
import { Controller, initial } from './controller'
import { capabilities, fallback, nativeHls, toMediaSec, toSourceMs } from './media'
import en from './en.json'
import zh from './zh-CN.json'

afterEach(() => vi.unstubAllGlobals())

it('maps original milliseconds to an offset media clock in both directions', () => {
  const anchor = { sourceAnchorMs: 2997000, mediaAnchorSec: 0.2 }
  expect(toMediaSec(3000000, anchor)).toBe(3.2)
  expect(toSourceMs(3.2, anchor)).toBe(3000000)
  expect(toSourceMs(toMediaSec(3001257, anchor), anchor)).toBe(3001257)
  expect(clock(183250, true)).toBe('03:03.250')
  expect(clock(3600000)).toBe('01:00:00')
})

it('never copies a stream after a confirmed decode failure', () => {
  const direct = { direct: true, copy_video: true, copy_audio: true }
  const remux = fallback(direct, false)!
  const full = fallback(direct, true)!
  expect(remux).toEqual({ ...direct, direct: false })
  expect(full).toEqual({ direct: false, copy_video: false, copy_audio: false })
  expect(fallback(remux, true)).toEqual(full)
  expect(fallback(full, false)).toBeUndefined()
})

it('compares container and both elementary streams independently', async () => {
  vi.stubGlobal('navigator', {})
  vi.stubGlobal('window', {
    MediaSource: { isTypeSupported: (s: string) => s.includes('avc1') || s.includes('mp4a') },
  })
  const media = {
    canPlayType: (s: string) => (s.startsWith('video/mp4') ? 'probably' : ''),
  } as HTMLVideoElement
  const v = {
    container_format: 'mov,mp4',
    filename: 'sample.mp4',
    streams: [
      { type: 'video', codec: 'h264' },
      { type: 'audio', codec: 'aac' },
    ],
  } as Video
  expect(await capabilities(v, media)).toEqual({ direct: true, copy_video: true, copy_audio: true })
  v.container_format = 'matroska,webm'
  v.filename = 'sample.mkv'
  v.streams[1].codec = 'dts'
  expect(await capabilities(v, media)).toEqual({ direct: false, copy_video: true, copy_audio: false })
  v.streams[0].codec = 'mpeg2video'
  v.streams[1].codec = 'aac'
  expect(await capabilities(v, media)).toEqual({ direct: false, copy_video: false, copy_audio: true })
})

it('uses MSE for growing playlists on browsers with tentative native HLS support', () => {
  vi.stubGlobal('window', { MediaSource: {} })
  const media = { canPlayType: () => 'maybe' } as unknown as HTMLVideoElement
  expect(nativeHls(media)).toBe(false)
  vi.stubGlobal('window', {})
  expect(nativeHls(media)).toBe(true)
})

it('ships matching player messages and named placeholders', () => {
  expect(Object.keys(en).sort()).toEqual(Object.keys(zh).sort())
  for (const key of Object.keys(en) as (keyof typeof en)[]) {
    expect(zh[key].match(/\{\w+\}/g)?.sort()).toEqual(en[key].match(/\{\w+\}/g)?.sort())
  }
})

class Media extends EventTarget {
  src = ''
  currentTime = 0
  readyState = 2
  paused = true
  error: null | { code: number } = null
  seekable = { start: () => 0.2, end: () => 30, length: 1 }
  buffered = this.seekable
  hasAttribute() {
    return !!this.src
  }
  removeAttribute() {
    this.src = ''
  }
  canPlayType() {
    return 'probably'
  }
  load() {
    this.currentTime = 0
    this.error = null
    if (this.src) this.dispatchEvent(new Event('loadedmetadata'))
  }
  play() {
    this.paused = false
    this.dispatchEvent(new Event('play'))
    this.dispatchEvent(new Event('playing'))
    return Promise.resolve()
  }
  pause() {
    if (this.paused) return
    this.paused = true
    this.dispatchEvent(new Event('pause'))
  }
}

const sample = { id: 1, source_version: 'v', duration_ms: 3600000, streams: [] } as unknown as Video
function response(id: string, source_anchor_ms: number) {
  return Response.json({
    id,
    source_anchor_ms,
    mode: id === 'direct' ? 'direct' : 'video',
    state: 'ready',
    url: '/media/' + id,
  })
}

it('keeps controls and idle release in sync with native pause and play', async () => {
  vi.useFakeTimers()
  vi.stubGlobal('window', globalThis)
  const released = vi.fn()
  vi.stubGlobal('fetch', async (_: string, options: RequestInit) => {
    if (options.method === 'DELETE') released()
    return response('direct', 0)
  })
  const el = new Media()
  let state = initial
  const player = new Controller(el as unknown as HTMLVideoElement, sample, (s) => {
    state = s
  })
  try {
    player.resume()
    await vi.advanceTimersByTimeAsync(0)
    expect(state.playing).toBe(true)
    el.pause()
    expect(state).toMatchObject({ playing: false, playWhenReady: false })
    player.toggle()
    expect(state.playing).toBe(true)

    player.toggle()
    await vi.advanceTimersByTimeAsync(119000)
    await el.play()
    await vi.advanceTimersByTimeAsync(2000)
    expect(state).toMatchObject({ playing: true, playWhenReady: true })
    expect(released).not.toHaveBeenCalled()

    el.pause()
    await vi.advanceTimersByTimeAsync(119999)
    expect(released).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(released).toHaveBeenCalledTimes(1)
    expect(state.session).toBeUndefined()
  } finally {
    player.destroy()
    vi.useRealTimers()
  }
})

it('ignores a queued pause from the previous source during a resolution change', async () => {
  const el = new Media()
  vi.stubGlobal('window', globalThis)
  vi.stubGlobal('fetch', async () => response('direct', 0))
  let state = initial
  const player = new Controller(el as unknown as HTMLVideoElement, sample, (s) => {
    state = s
  })
  try {
    player.resume()
    await vi.waitFor(() => expect(state.playing).toBe(true))
    el.readyState = 0
    player.setResolution(720)
    await vi.waitFor(() => expect(state.session).toBeDefined())
    el.dispatchEvent(new Event('pause'))
    el.readyState = 2
    el.dispatchEvent(new Event('loadedmetadata'))
    expect(state.playing).toBe(true)
    el.dispatchEvent(new Event('pause'))
    expect(state.playing).toBe(true)
  } finally {
    player.destroy()
  }
})

it('retains the current frame and play intent across decode fallback, remote seeks and external playback', async () => {
  const el = new Media()
  vi.stubGlobal('window', globalThis)
  const requests: number[] = []
  vi.stubGlobal('fetch', async (_: string, options: RequestInit) => {
    if (options.method === 'DELETE') return new Response(null, { status: 204 })
    const body = JSON.parse(String(options.body))
    requests.push(body.start_ms)
    return response(body.direct ? 'direct' : 'hls', body.direct ? 0 : body.start_ms - 3000)
  })
  let state = initial
  const player = new Controller(el as unknown as HTMLVideoElement, sample, (s) => {
    state = s
  })
  try {
    player.resume()
    await vi.waitFor(() => expect(state.playing).toBe(true))
    player.seek(3000000)
    expect(el.currentTime).toBe(3000)
    el.error = { code: 3 }
    el.dispatchEvent(new Event('error'))
    await vi.waitFor(() => expect(state.session?.mode).toBe('video'))
    expect(el.currentTime).toBe(3.2)
    expect(player.current()).toBe(3000000)
    expect(state.playing).toBe(true)
    player.toggle()
    player.seek(300000)
    await vi.waitFor(() => expect(state.seeking).toBe(false))
    expect(state.playing).toBe(false)
    expect(player.current()).toBe(300000)
    player.suspend()
    expect(player.current()).toBe(300000)
    player.resume()
    await vi.waitFor(() => expect(state.playing).toBe(true))
    expect(requests).toEqual([0, 3000000, 300000, 300000])
  } finally {
    player.destroy()
  }
})

it('keeps a temporary resolution through seeks and suspension without starting an idle video', async () => {
  const el = new Media()
  vi.stubGlobal('window', globalThis)
  const requests: number[][] = []
  vi.stubGlobal('fetch', async (_: string, options: RequestInit) => {
    if (options.method === 'DELETE') return new Response(null, { status: 204 })
    const { start_ms, max_resolution } = JSON.parse(String(options.body))
    requests.push([start_ms, max_resolution])
    return max_resolution === 480 ? response('scaled', start_ms) : response('direct', 0)
  })
  let state = initial
  const player = new Controller(
    el as unknown as HTMLVideoElement,
    sample,
    (s) => {
      state = s
    },
    1080,
  )
  try {
    player.setResolution(480)
    expect(state.resolution).toBe(480)
    expect(state.loading).toBe(false)
    expect(requests).toEqual([])
    player.seek(5000)
    await vi.waitFor(() => expect(state.session?.mode).toBe('video'))
    expect(state.playing).toBe(false)
    player.setResolution(480)
    player.seek(60000)
    await vi.waitFor(() => expect(state.seeking).toBe(false))
    expect(player.current()).toBe(60000)
    player.suspend()
    expect(state.resolution).toBe(480)
    expect(state.session).toBeUndefined()
    player.resume()
    await vi.waitFor(() => expect(state.playing).toBe(true))
    player.setResolution(0)
    await vi.waitFor(() => expect(state.session?.mode).toBe('direct'))
    expect(state.playing).toBe(true)
    expect(player.current()).toBe(60000)
    expect(requests).toEqual([
      [5000, 480],
      [60000, 480],
      [60000, 480],
      [60000, 0],
    ])
  } finally {
    player.destroy()
  }
})

it('releases superseded leases before the latest seek and never mounts stale media', async () => {
  const el = new Media()
  vi.stubGlobal('window', globalThis)
  const actions: string[] = []
  let finish!: (response: Response) => void
  vi.stubGlobal('fetch', async (url: string, opts: RequestInit) => {
    if (opts.method === 'DELETE') {
      actions.push('delete ' + url.split('/').at(-1))
      return new Response(null, { status: 204 })
    }
    const start = JSON.parse(String(opts.body)).start_ms
    actions.push('create ' + start)
    return start === 1000
      ? new Promise<Response>((resolve) => {
          finish = resolve
        })
      : response('direct', 0)
  })
  const player = new Controller(el as unknown as HTMLVideoElement, sample, () => {})
  try {
    player.seek(1000)
    await vi.waitFor(() => expect(actions).toHaveLength(1))
    player.seek(2000)
    player.seek(3000)
    finish(response('stale', 0))
    await vi.waitFor(() => expect(el.currentTime).toBe(3))
    expect(actions).toEqual(['create 1000', 'delete stale', 'create 3000'])
  } finally {
    player.destroy()
  }
})
