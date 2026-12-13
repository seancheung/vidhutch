export function parseTime(value: string) {
  const m = /^(?:(\d+):)?([0-5]?\d):([0-5]\d)(?:\.(\d{1,3}))?$/.exec(value.trim())
  if (!m) return -1
  const ms =
    (Number(m[1] || 0) * 3600 + Number(m[2]) * 60 + Number(m[3])) * 1000 + Number((m[4] || '').padEnd(3, '0'))
  return Number.isSafeInteger(ms) ? ms : -1
}
export type Intent = { player: 'mpv' | 'vlc'; point: { marker_id: number } | { start_ms: number } }
export function externalURL(
  id: number,
  { player, point }: Intent,
  http = false,
  origin = window.location.origin,
) {
  const server = new URL(origin)
  if (server.protocol !== 'http:' && server.protocol !== 'https:')
    throw new TypeError('Invalid server origin')
  const source = 'marker_id' in point ? 'marker_id=' + point.marker_id : 'start_ms=' + point.start_ms
  const via = http ? '&via=http' : ''
  return `vidhutch://play?video_id=${id}&player=${player}&${source}${via}&server=${encodeURIComponent(server.origin)}`
}
