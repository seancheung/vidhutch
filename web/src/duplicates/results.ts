import type { Item } from '../api'

export type Candidate = Pick<
  Item,
  | 'id'
  | 'title'
  | 'source_version'
  | 'thumbnail_url'
  | 'mount_path'
  | 'relative_path'
  | 'duration_ms'
  | 'width'
  | 'height'
>
export type Group = { size_bytes: number; videos: Candidate[] }
export type Results = Record<string, { hash: string } | { error: string }>

export function sourceKey(video: Pick<Candidate, 'id' | 'source_version'>) {
  return video.id + '/' + video.source_version
}

// A single size can contain several independent sets of identical files.
// Display short labels, but always compare the complete digest.
export function compare(videos: Pick<Candidate, 'id' | 'source_version'>[], results: Results) {
  const counts = new Map<string, number>()
  let verified = 0
  let failed = 0
  for (const video of videos) {
    const result = results[sourceKey(video)]
    if (!result) continue
    if ('error' in result) {
      failed++
      continue
    }
    verified++
    counts.set(result.hash, (counts.get(result.hash) ?? 0) + 1)
  }
  const matches = new Map<string, number>()
  for (const [hash, count] of counts) {
    if (count > 1) matches.set(hash, matches.size + 1)
  }
  const complete = verified === videos.length
  const status =
    complete && counts.size === 1
      ? 'same'
      : matches.size
        ? 'sets'
        : complete
          ? 'different'
          : verified
            ? 'incomplete'
            : 'possible'
  return { status, matches, failed }
}
