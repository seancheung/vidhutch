import type { Video } from '../api'

export type Anchor = { sourceAnchorMs: number; mediaAnchorSec: number }
export type Capabilities = { direct: boolean; copy_video: boolean; copy_audio: boolean }
type Stream = Video['streams'][number]

export const toSourceMs = (mediaSec: number, a: Anchor) =>
  a.sourceAnchorMs + Math.round((mediaSec - a.mediaAnchorSec) * 1000)
export const toMediaSec = (sourceMs: number, a: Anchor) =>
  a.mediaAnchorSec + (sourceMs - a.sourceAnchorMs) / 1000

export function stream(video: Video, type: string) {
  const matches = video.streams.filter((s) => s.type === type)
  return matches.find((s) => s.is_default) ?? matches[0]
}

// Some browsers return "maybe" for HLS but treat a growing playlist as
// unseekable live TV. Use MSE on those clients for explicit start offsets.
export function nativeHls(el: HTMLVideoElement) {
  const answer = el.canPlayType('application/vnd.apple.mpegurl')
  return answer === 'probably' || (!!answer && !window.MediaSource)
}

// RFC 6381 codec strings are used for both container and stream probes.
function codec(s: Stream) {
  const ten = (s.bit_depth ?? 8) > 8 || s.pixel_format?.includes('10')
  const profile = s.profile?.toLowerCase() ?? ''
  switch (s.codec) {
    case 'h264': {
      const id = ten
        ? '6e00'
        : profile.includes('baseline')
          ? '42e0'
          : profile.includes('main')
            ? '4d00'
            : '6400'
      const level = s.level && s.level > 0 ? s.level : 40
      return 'avc1.' + id + level.toString(16).padStart(2, '0')
    }
    case 'hevc':
      return ten ? 'hvc1.2.4.L153.B0' : 'hvc1.1.6.L120.B0'
    case 'av1':
      return ten ? 'av01.0.08M.10' : 'av01.0.08M.08'
    case 'vp9':
      return ten ? 'vp09.02.10.10' : 'vp9'
    case 'vp8':
    case 'opus':
    case 'vorbis':
    case 'flac':
      return s.codec
    case 'aac':
      return profile.includes('he-aac') ? 'mp4a.40.5' : 'mp4a.40.2'
    case 'mp3':
      return 'mp4a.40.34'
    case 'ac3':
      return 'ac-3'
    case 'eac3':
      return 'ec-3'
    default:
      return ''
  }
}

async function supported(s: Stream, contentType: string, type: MediaDecodingType, bitrate: number) {
  if (!navigator.mediaCapabilities?.decodingInfo) return true
  const [n, d] = (s.frame_rate ?? '').split('/').map(Number)
  const framerate = n > 0 && d > 0 ? n / d : 30
  const media =
    s.type === 'video'
      ? { video: { contentType, bitrate, width: s.width ?? 1920, height: s.height ?? 1080, framerate } }
      : {
          audio: {
            contentType,
            bitrate: 160000,
            channels: String(s.channels ?? 2),
            samplerate: s.sample_rate ?? 48000,
          },
        }
  try {
    return (await navigator.mediaCapabilities.decodingInfo({ type, ...media })).supported
  } catch {
    // Some browsers expose only part of MediaCapabilities.
    return true
  }
}

export async function capabilities(video: Video, el: HTMLVideoElement): Promise<Capabilities> {
  const v = stream(video, 'video'),
    a = stream(video, 'audio')
  // A file waiting for ffprobe can still be opened by the browser.
  if (!v) return { direct: true, copy_video: false, copy_audio: false }
  const vc = codec(v),
    ac = a ? codec(a) : ''
  const format = video.container_format?.split(',') ?? []
  const mp4 = format.includes('mp4') || format.includes('mov')
  const webm = format.includes('webm') && /\.webm$/i.test(video.filename)
  const container = mp4 ? 'mp4' : webm ? 'webm' : ''
  const bitrate = video.bitrate ?? 5000000
  const codecs = a ? vc + ',' + ac : vc
  const mime = (s: Stream, c: string) => `${s.type}/${c}; codecs="${codec(s)}"`
  const native = nativeHls(el)
  const check = async (s: Stream) => {
    if (!s || !codec(s)) return false
    const target = mime(s, 'mp4')
    if (native) return !!el.canPlayType(target) && (await supported(s, target, 'file', bitrate))
    return (
      !!window.MediaSource?.isTypeSupported(target) && (await supported(s, target, 'media-source', bitrate))
    )
  }
  const direct = Boolean(
    container && vc && (!a || ac) && el.canPlayType(`video/${container}; codecs="${codecs}"`),
  )
  const [directVideo, directAudio, copyVideo, copyAudio] = await Promise.all([
    direct && supported(v, mime(v, container), 'file', bitrate),
    !a || (direct && supported(a, mime(a, container), 'file', bitrate)),
    ['h264', 'hevc', 'av1'].includes(v.codec) && check(v),
    !!a && ['aac', 'ac3', 'eac3'].includes(a.codec) && check(a),
  ])
  return { direct: directVideo && directAudio, copy_video: copyVideo, copy_audio: copyAudio }
}

// Discard the failed route permanently for this playback attempt. A confirmed
// decode error also rules out copying an unknown failing elementary stream.
export function fallback(c: Capabilities, decodeError: boolean): Capabilities | undefined {
  if (!c.direct && !c.copy_video && !c.copy_audio) return
  if (c.direct && !decodeError) return { ...c, direct: false }
  return { direct: false, copy_video: false, copy_audio: false }
}
