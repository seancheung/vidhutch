import { type Query, QueryClient, useMutation, useQuery } from '@tanstack/react-query'
export type Marker = {
  id: number
  name: string
  position_ms: number
  updated_at: number
  thumbnail_url: string | null
}
export type Stream = {
  stream_index: number
  type: string
  codec: string
  profile: string | null
  level: number | null
  pixel_format: string | null
  bit_depth: number | null
  width: number | null
  height: number | null
  rotation: number | null
  frame_rate: string | null
  channels: number | null
  sample_rate: number | null
  is_default: boolean
  language: string | null
}
export type Item = {
  id: number
  media_file_id: number
  media_root_id: number
  library_id: number
  available: boolean
  title: string
  is_favorite: boolean
  updated_at: number
  root_name: string
  mount_path: string
  enabled: boolean
  relative_path: string
  filename: string
  size_bytes: number
  modified_at: number
  source_version: string
  duration_ms: number | null
  width: number | null
  height: number | null
  container_format: string | null
  bitrate: number | null
  status: string
  thumbnail_status: string | null
  thumbnail_url: string | null
  tags: string[]
  markers: Marker[]
}
export type Video = Item & {
  streams: Stream[]
  tag_extraction_configured: boolean
  thumbnail_mode: ThumbnailMode
}
export type Scan = {
  mount_path: string
  id: number
  status: string
  total_files: number
  new_files: number
  modified_files: number
  missing_files: number
  failed_files: number
  started_at: number | null
  finished_at: number | null
  job_id: number
  root_name: string
  pending: number
  errors: number
  error_message: string | null
  error_detail: string | null
}
export const thumbnailModes = ['manual', 'auto', 'disabled'] as const
export type ThumbnailMode = (typeof thumbnailModes)[number]
export type ThumbnailSettings = {
  rows: number
  cols: number
  max_edge: number
  start_offset: number
  end_offset: number
  format: 'jpeg' | 'webp'
  jpeg_quality: number
  filter_black_frames: boolean
  deduplicate_similar: boolean
}
export const defaultThumbnailSettings: ThumbnailSettings = {
  rows: 3,
  cols: 3,
  max_edge: 1080,
  start_offset: 1,
  end_offset: 1,
  format: 'jpeg',
  jpeg_quality: 80,
  filter_black_frames: true,
  deduplicate_similar: false,
}

export function invalidThumbnailOffsets(settings: ThumbnailSettings, durationMs: number | null) {
  if (durationMs == null) return false
  const { start_offset, end_offset } = settings
  if (durationMs <= 2000 && start_offset === 1 && end_offset === 1) return false
  return Math.round((start_offset + end_offset) * 1000) >= durationMs
}

export type TitleRule = {
  mode: 'text' | 'regex'
  pattern: string
  replacement: string
}
export type TagExtraction = {
  enabled: boolean
  pattern: string
  exclude_pattern: string
  remove_from_title: boolean
}
export const defaultTagExtraction: TagExtraction = {
  enabled: false,
  pattern: '',
  exclude_pattern: '',
  remove_from_title: true,
}
export function tagExtractionConfigured(value: TagExtraction) {
  return value.pattern.trim().length > 0
}
export type Library = {
  id: number
  name: string
  ignore_patterns: string[]
  title_rules: TitleRule[]
  tag_extraction: TagExtraction
  thumbnail_mode: ThumbnailMode
  thumbnail_settings: ThumbnailSettings
  sort_order: number
  cover_url: string | null
  folder_count: number
  video_count: number
  created_at: number
  updated_at: number
}
export type Mount = { id: number; path: string; available: boolean }
export type Root = {
  library_id: number
  available: boolean
  id: number
  name: string
  mount_path: string
  external_playback_prefix: string | null
  enabled: boolean
  include_subfolders: boolean
  last_scanned_at: number | null
  video_count: number
  missing: number
  scan: Scan | null
}
export type Summary = {
  libraries: number
  eligible: number
  videos: number
  roots: number
  scanning: number
  discovered: number
  awaiting: number
  running: number
  queued: number
  can_clear_jobs: boolean
  failed: number
  paused: boolean
  ready: number
  playing: boolean
}
export type Job = {
  mount_path: string | null
  id: number
  type: string
  status: string
  scan_run_id: number | null
  progress: number | null
  attempts: number
  error_message: string | null
  error_detail: string | null
  started_at: number | null
  finished_at: number | null
  target: string
  total_files: number
  processed_files: number
  updated_files: number
}
export const resolutions = [0, 2160, 1440, 1080, 720, 480] as const
export type Resolution = (typeof resolutions)[number]
export type Settings = {
  'queue.paused': boolean
  'queue.concurrency': number
  'player.show_timeline_markers': boolean
  'player.generate_marker_thumbnails': boolean
  'player.default_muted': boolean
  readonly 'transcode.hardware_backends': readonly string[]
  'transcode.acceleration': string
  'transcode.max_concurrent': number
  'transcode.max_resolution': Resolution
  'transcode.cpu_fallback': boolean
  'hls.segment_duration': number
}
export type Page<T> = { items: T[]; total: number }
export type Session = {
  id: string
  video_id: number
  mode: string
  state: string
  backend: string
  decoder: string
  encoder: string
  audio_codec: string
  fallback: string
  error: string
  started_at: number
  position_ms: number
}
export type Hardware = { backend: string; encoder: string; available: boolean; error: string }
export const cache = new QueryClient({
  defaultOptions: { queries: { retry: 1, staleTime: 5000, refetchOnWindowFocus: true } },
})
export async function api<T>(path: string, method = 'GET', data?: unknown, signal?: AbortSignal): Promise<T> {
  const res = await fetch('/api' + path, {
    method,
    headers: data instanceof Blob ? undefined : { 'Content-Type': 'application/json' },
    body: data instanceof Blob ? data : JSON.stringify(data),
    signal,
  }).catch((e) => {
    if (signal?.aborted) throw e
    throw new Error('network')
  })
  const result = res.status === 204 ? null : await res.json().catch(() => null)
  if (!res.ok) throw new Error(result?.code || 'generic')
  return result as T
}
export function useData<T>(path: string, enabled = true, scannedAt?: number | null) {
  return useQuery({
    queryKey: scannedAt == null ? ['server', path] : ['server', path, scannedAt],
    queryFn: ({ signal }) => api<T>(path, 'GET', undefined, signal),
    enabled,
  })
}
type Resource = 'queue' | 'playback' | 'settings' | 'catalog'

function affected(path: string, resources?: Resource[]) {
  // Initial snapshots, reconnects and offline polling cover all resources.
  if (!resources?.length || path === '/summary') return true
  if (path === '/settings') return resources.includes('settings')
  if (path === '/playback/sessions') return resources.includes('playback')
  if (resources.includes('catalog')) return true
  if (path === '/collections') return false
  // Browse results and file probes depend on their own folder's scan, not
  // progress on every queued job. The /roots list itself carries that scan.
  return resources.includes('queue') && !path.startsWith('/mounts') && !path.startsWith('/roots/')
}

// Each in-flight request gets at most one follow-up. A write that arrives
// mid-fetch must await that fresh snapshot, even under continuous SSE traffic.
const followUps = new WeakMap<Promise<unknown>, Promise<void>>()

function refreshQuery(query: Query) {
  const reload = () =>
    cache.invalidateQueries({ queryKey: query.queryKey, exact: true }, { cancelRefetch: false })
  const current = query.promise
  if (!current || query.state.fetchStatus !== 'fetching') return reload()
  let next = followUps.get(current)
  if (!next) {
    next = current.then(reload, reload)
    followUps.set(current, next)
  }
  return next
}

export async function refresh(resources?: Resource[]) {
  const queries = cache.getQueryCache()
  const requests = []
  for (const query of queries.findAll({ queryKey: ['server'] })) {
    const path = String(query.queryKey[1])
    if (!affected(path, resources)) continue
    if (query.isActive()) requests.push(refreshQuery(query))
    // An inactive page can still point at a deleted video or marker thumbnail.
    else if (/^\/(videos|markers|duplicates)\b/.test(path)) queries.remove(query)
    else query.invalidate()
  }
  await Promise.all(requests)
}
export function useWrite<T = unknown>(after?: (result: T) => void) {
  return useMutation({
    mutationFn: ({ path, method = 'POST', data = {} }: { path: string; method?: string; data?: unknown }) =>
      api<T>(path, method, data),
    onSuccess: async (result, { path }) => {
      await refresh([path === '/settings' ? 'settings' : path === '/hardware/test' ? 'playback' : 'catalog'])
      after?.(result)
    },
  })
}
export const useSummary = () => useData<Summary>('/summary')
export const useRoots = () => useData<Root[]>('/roots')
export const useLibraries = () => useData<Library[]>('/libraries')
export const useMounts = () => useData<Mount[]>('/mounts')
export function joinPath(root: string, path: string) {
  const separator = root.includes('\\') ? '\\' : '/'
  return root.replace(/[\\/]$/, '') + separator + path.replaceAll('/', separator)
}
export const pathOf = (video: Item) => joinPath(video.mount_path, video.relative_path)
export function clock(ms: number | null, precise = false) {
  if (ms == null) return '—'
  const s = Math.floor(ms / 1000),
    parts = [Math.floor(s / 60) % 60, s % 60]
  if (s >= 3600) parts.unshift(Math.floor(s / 3600))
  return (
    parts.map((v) => String(v).padStart(2, '0')).join(':') +
    (precise ? '.' + String(ms % 1000).padStart(3, '0') : '')
  )
}
