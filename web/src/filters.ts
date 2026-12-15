import type { Library, Root } from './api'

export type Scope = 'library' | 'root'
export type Selection = Record<Scope, string[]>
export type ScanScope = { library?: number; root?: never } | { library?: never; root?: number }

export function scanBody({ library, root }: ScanScope) {
  if (library !== undefined) return { library_id: library }
  if (root !== undefined) return { root_id: root }
  return {}
}

// Preserve exact decimal strings, even for stale IDs outside JS's safe integer range.
export function validID(id: string) {
  return /^[1-9]\d{0,18}$/.test(id) && BigInt(id) <= 9223372036854775807n
}
function canonical(ids: string[]) {
  return [...new Set(ids)].sort((a, b) => a.length - b.length || a.localeCompare(b, 'en'))
}
export function scopeFrom(params: URLSearchParams, key: Scope) {
  const values = canonical(params.getAll(key))
  return { invalid: values.some((id) => !validID(id)), values }
}
export function withScope(input: URLSearchParams, selection: Selection) {
  const next = new URLSearchParams(input)
  next.delete('page')
  for (const key of ['library', 'root'] as const) {
    next.delete(key)
    for (const id of canonical(selection[key])) next.append(key, id)
  }
  return next
}
export function pageFrom(input: URLSearchParams) {
  const page = Number(input.get('page'))
  return Number.isSafeInteger(page * 60) && Number.isInteger(page) && page > 0 ? page : 1
}
export const videoSorts = ['name', 'size', 'duration', 'resolution', 'created', 'modified', 'added'] as const
export function sortFrom(input: URLSearchParams) {
  const sort = input.get('sort')
  return videoSorts.find((key) => key === sort) ?? 'added'
}
export function orderFrom(input: URLSearchParams) {
  return input.get('order') === 'asc' ? 'asc' : 'desc'
}

export const resolutionBands = ['2160', '1440', '1080', '720', '480', 'below480', 'unknown'] as const
export type ResolutionBand = (typeof resolutionBands)[number]

export function resolutionFiltersFrom(params: URLSearchParams): ResolutionBand[] {
  const requested = params.getAll('resolution').flatMap((value) => value.split(','))
  return resolutionBands.filter((band) => requested.includes(band))
}

function setResolutions(params: URLSearchParams, values: readonly ResolutionBand[]) {
  if (values.length) params.set('resolution', values.join(','))
  else params.delete('resolution')
}

export function withResolutions(params: URLSearchParams, values: readonly ResolutionBand[]) {
  const next = new URLSearchParams(params)
  next.delete('page')
  setResolutions(
    next,
    resolutionBands.filter((band) => values.includes(band)),
  )
  return next
}

export const searchFields = ['title', 'path', 'tags', 'markers'] as const
export type SearchField = (typeof searchFields)[number]

export function searchPhrase(value: string) {
  return /[\s"]/.test(value) ? `"${value.replaceAll('"', '""')}"` : value
}

export function tagSearchURL(tag: string) {
  return '/?' + new URLSearchParams({ q: searchPhrase(tag), fields: 'tags' })
}

export function searchFieldsFrom(params: URLSearchParams): readonly SearchField[] {
  const requested = params.get('fields')?.split(',')
  const selected = searchFields.filter((field) => requested?.includes(field))
  return selected.length ? selected : searchFields
}

export function toggleSearchField(params: URLSearchParams, field: SearchField) {
  const current = searchFieldsFrom(params)
  const selected = searchFields.filter((key) => current.includes(key) !== (key === field))
  if (!selected.length) return params
  const next = new URLSearchParams(params)
  if (selected.length === searchFields.length) next.delete('fields')
  else next.set('fields', selected.join(','))
  if (next.get('q')?.trim()) next.delete('page')
  return next
}

export function videoSearch(input: URLSearchParams) {
  const next = withScope(input, { library: input.getAll('library'), root: input.getAll('root') })
  next.delete('collection')
  next.delete('view')
  next.delete('limit')
  setResolutions(next, resolutionFiltersFrom(input))
  const fields = searchFieldsFrom(input)
  if (fields.length === searchFields.length || !input.get('q')?.trim()) next.delete('fields')
  else next.set('fields', fields.join(','))
  next.set('sort', sortFrom(input))
  next.set('order', orderFrom(input))
  next.set('offset', String((pageFrom(input) - 1) * 60))
  next.sort()
  return next.toString()
}

export const advancedKeys = [
  'min_seconds',
  'max_seconds',
  'min_mb',
  'max_mb',
  'added_days',
  'orientation',
  'codec',
  'edited',
  'thumbnail',
  'status',
  'tagged',
  'tag',
  'exclude_tag',
  'tag_mode',
] as const

export function withAdvanced(input: URLSearchParams, filters: URLSearchParams) {
  const next = new URLSearchParams(input)
  for (const key of advancedKeys) {
    next.delete(key)
    for (const value of filters.getAll(key)) {
      if (value && (key !== 'tag_mode' || (value === 'any' && filters.has('tag')))) next.append(key, value)
    }
  }
  next.delete('page')
  return next
}

export function collectionQuery(input: URLSearchParams) {
  const search = new URLSearchParams(videoSearch(input))
  const saved = new URLSearchParams()
  for (const key of [
    'q',
    'fields',
    'library',
    'root',
    'resolution',
    'favorite',
    'marked',
    'available',
    'order',
    'sort',
    ...advancedKeys,
  ]) {
    for (const value of search.getAll(key)) if (value) saved.append(key, value)
  }
  saved.sort()
  return saved.toString()
}

type FolderChoice = {
  id: string
  name: string
  path: string
  count: number
  issue?: 'disabled' | 'unavailable'
}
export type LibraryChoice = {
  id: string
  name: string
  count: number
  folders: FolderChoice[]
}

export function catalog(
  libraries: Pick<Library, 'id' | 'name' | 'video_count'>[],
  roots: Pick<Root, 'id' | 'name' | 'library_id' | 'mount_path' | 'available' | 'enabled' | 'video_count'>[],
) {
  const names = new Map<string, number>()
  for (const { name } of libraries) names.set(name, (names.get(name) ?? 0) + 1)
  const groups = new Map<string, LibraryChoice>()
  for (const { id, name, video_count } of libraries) {
    groups.set(String(id), {
      id: String(id),
      name: names.get(name)! > 1 ? name + ' · #' + id : name,
      count: video_count,
      folders: [],
    })
  }
  for (const root of roots) {
    const id = String(root.library_id)
    // The two endpoints can refresh on opposite sides of a folder move.
    if (!groups.has(id)) groups.set(id, { id, name: '#' + id, folders: [], count: 0 })
    groups.get(id)!.folders.push({
      id: String(root.id),
      name: root.name,
      path: root.mount_path,
      count: root.video_count,
      issue: !root.available ? 'unavailable' : !root.enabled ? 'disabled' : undefined,
    })
  }
  return [...groups.values()]
}

export function searchCatalog(groups: LibraryChoice[], query: string) {
  const term = query.trim().toLowerCase()
  const matches = (value: string) => value.toLowerCase().includes(term)
  return groups.flatMap((group) => {
    if (!term || matches(group.name)) return [{ group, folders: group.folders }]
    const folders = group.folders.filter((folder) => matches(folder.name) || matches(folder.path))
    return folders.length ? [{ group, folders }] : []
  })
}

export function scopeState(groups: LibraryChoice[], selection: Selection) {
  const libraries = new Set(selection.library)
  const folders = new Set(selection.root)
  for (const group of groups) {
    if (libraries.has(group.id)) for (const folder of group.folders) folders.add(folder.id)
  }
  function checked(items: FolderChoice[]) {
    const count = items.filter((item) => folders.has(item.id)).length
    return count === 0 ? false : count === items.length ? true : 'mixed'
  }
  function libraryState(group: LibraryChoice) {
    return libraries.has(group.id) || checked(group.folders)
  }
  function toggleLibrary(group: LibraryChoice): Selection {
    const next = new Set(libraries)
    if (libraryState(group) === true) next.delete(group.id)
    else next.add(group.id)
    const children = new Set(group.folders.map((folder) => folder.id))
    return { library: [...next], root: selection.root.filter((id) => !children.has(id)) }
  }
  function toggleFolders(items: FolderChoice[]): Selection {
    const library = new Set(libraries)
    const root = new Set(selection.root)
    if (checked(items) === true) {
      // Removing a subset of a whole library makes its remaining folders explicit.
      const remove = new Set(items.map((folder) => folder.id))
      for (const group of groups) {
        if (library.has(group.id) && group.folders.some((folder) => remove.has(folder.id))) {
          library.delete(group.id)
          for (const folder of group.folders) root.add(folder.id)
        }
      }
      for (const id of remove) root.delete(id)
    } else {
      for (const { id } of items) if (!folders.has(id)) root.add(id)
    }
    return { library: [...library], root: [...root] }
  }
  return { folders, checked, libraryState, toggleLibrary, toggleFolders }
}
