import type { Root } from '../api'

export type Location = {
  mount_id: number
  relative_path: string
  include_subfolders: boolean
  path: string
}

export type FolderDraft = {
  path: string
  name: string
  enabled: boolean
  include_subfolders: boolean
  prefix: string
  id?: number
  mount_id?: number
  relative_path?: string
}

export function parseIgnorePatterns(text: string) {
  return text
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
}

const drivePath = /^[A-Z]:[\\/]/i

export function localFilePrefix(path: string) {
  if (!drivePath.test(path)) return
  const [drive, ...parts] = path.split(/[\\/]/)
  if (parts.at(-1) === '') parts.pop()
  if (parts.some((part) => !part || /[<>:"|?*]|[. ]$/.test(part))) return
  // Encode literal filesystem names once, including percent signs and the
  // punctuation the server escapes when it normalizes the prefix.
  const encoded = parts.map((part) =>
    encodeURIComponent(part).replace(/[!'()]/g, (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase()),
  )
  return 'file:///' + drive.toUpperCase() + '/' + encoded.join('/')
}

function pathKey(path: string) {
  // Only Windows paths are case-insensitive. Compare complete path components.
  const value = drivePath.test(path) ? path.toLowerCase().replaceAll('\\', '/') : path
  return value.replace(/\/+$/, '') + '/'
}

export function overlap(path: string, paths: string[]) {
  const candidate = pathKey(path)
  return paths.find((item) => {
    const existing = pathKey(item)
    return candidate.startsWith(existing) || existing.startsWith(candidate)
  })
}

export function newFolder(location: Location): FolderDraft {
  const name = location.path.split(/[\\/]/).filter(Boolean).at(-1) ?? location.path
  return { ...location, name, enabled: true, prefix: '' }
}

export function fromRoot(root: Root): FolderDraft {
  return {
    path: root.mount_path,
    name: root.name,
    enabled: root.enabled,
    include_subfolders: root.include_subfolders,
    id: root.id,
    prefix: root.external_playback_prefix ?? '',
  }
}

export function folderPayload({ path, prefix, ...folder }: FolderDraft) {
  return { ...folder, external_playback_prefix: prefix.trim() || null }
}
