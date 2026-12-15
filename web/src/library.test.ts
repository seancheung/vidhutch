import { describe, expect, it } from 'vitest'
import { messages, matchLanguage, translate } from './i18n'
import {
  catalog,
  collectionQuery,
  orderFrom,
  resolutionBands,
  resolutionFiltersFrom,
  scanBody,
  scopeFrom,
  scopeState,
  searchCatalog,
  searchFieldsFrom,
  sortFrom,
  tagSearchURL,
  toggleSearchField,
  videoSearch,
  withAdvanced,
  withResolutions,
  withScope,
} from './filters'
import { externalURL, parseTime } from './markers'
import { clock, defaultThumbnailSettings, invalidThumbnailOffsets } from './api'

describe('Smart collections and advanced filters', () => {
  it('keeps the choices and sort order without saving presentation or pagination', () => {
    const params = new URLSearchParams(
      'view=list&page=3&library=2&collection=4&sort=size&order=asc&q=trail&fields=title,markers&added_days=7&tag=A%2BB&tag=Trip&exclude_tag=Demo&tag_mode=any&relink=1',
    )
    const saved = new URLSearchParams(collectionQuery(params))
    expect(saved.getAll('tag')).toEqual(['A+B', 'Trip'])
    expect(saved.get('exclude_tag')).toBe('Demo')
    expect(saved.get('added_days')).toBe('7')
    expect(saved.get('fields')).toBe('title,markers')
    expect(saved.get('sort')).toBe('size')
    for (const key of ['page', 'view', 'collection', 'limit', 'offset', 'relink'])
      expect(saved.has(key)).toBe(false)
    expect(collectionQuery(saved)).toBe(collectionQuery(params))
    expect(new URLSearchParams(videoSearch(params)).has('collection')).toBe(false)
  })
  it('applies and resets advanced conditions without disturbing other filters', () => {
    const original = new URLSearchParams('root=3&marked=1&collection=7&page=4&thumbnail=1')
    const next = withAdvanced(
      original,
      new URLSearchParams('min_seconds=30&tag_mode=any&edited=0&thumbnail=0'),
    )
    expect(next.has('tag_mode')).toBe(false)
    expect(next.has('page')).toBe(false)
    expect(next.get('thumbnail')).toBe('0')
    expect(withAdvanced(next, new URLSearchParams()).toString()).toBe('root=3&marked=1&collection=7')
    expect(original.get('page')).toBe('4')
  })
})

describe('New library thumbnail settings', () => {
  it('starts with a 3×3 grid, one-second offsets and only the black frame filter enabled', () => {
    expect(defaultThumbnailSettings).toMatchObject({
      rows: 3,
      cols: 3,
      start_offset: 1,
      end_offset: 1,
      filter_black_frames: true,
      deduplicate_similar: false,
    })
  })
  it('allows full-clip sampling for short videos only with the default offset pair', () => {
    expect(invalidThumbnailOffsets(defaultThumbnailSettings, 2000)).toBe(false)
    expect(invalidThumbnailOffsets(defaultThumbnailSettings, 40)).toBe(false)
    const custom = { ...defaultThumbnailSettings, start_offset: 0.5, end_offset: 1.5 }
    expect(invalidThumbnailOffsets(custom, 2000)).toBe(true)
    expect(invalidThumbnailOffsets(custom, 2001)).toBe(false)
  })
})

describe('Resolution filters', () => {
  it('keeps valid bands in display order and normalizes equivalent server queries', () => {
    const params = new URLSearchParams('resolution=720,unknown,1080,720&resolution=4320,below480&page=3')
    expect(resolutionFiltersFrom(params)).toEqual(['1080', '720', 'below480', 'unknown'])
    const canonical = new URLSearchParams('resolution=1080,720,below480,unknown&page=3')
    expect(videoSearch(params)).toBe(videoSearch(canonical))
    const request = new URLSearchParams(videoSearch(params))
    expect(request.getAll('resolution')).toEqual(['1080,720,below480,unknown'])
    expect(request.get('offset')).toBe('120')
  })

  it('resets only pagination when selecting or clearing bands', () => {
    const base = 'root=2&q=film&fields=tags&marked=1&sort=resolution&order=asc&view=list'
    const original = new URLSearchParams(base + '&page=4')
    const selected = withResolutions(original, ['480', '2160', '1440', '480'])
    expect(selected.get('resolution')).toBe('2160,1440,480')
    expect(selected.has('page')).toBe(false)
    expect(original.toString()).toBe(base + '&page=4')
    expect(withResolutions(selected, []).toString()).toBe(base)
    expect(resolutionFiltersFrom(withResolutions(original, resolutionBands))).toEqual(resolutionBands)
  })

  it('omits the filter when no valid band is selected', () => {
    for (const query of ['', 'resolution=', 'resolution=4320,invalid']) {
      const params = new URLSearchParams(query)
      expect(resolutionFiltersFrom(params)).toEqual([])
      expect(new URLSearchParams(videoSearch(params)).has('resolution')).toBe(false)
    }
  })
})

describe('Keyword search fields', () => {
  it('opens each tag as a single search term scoped to tags', () => {
    expect(tagSearchURL('Hiking')).toBe('/?q=Hiking&fields=tags')
    const params = new URL(tagSearchURL('夏天 "A&B" + #1'), 'http://localhost').searchParams
    expect(params.get('q')).toBe('"夏天 ""A&B"" + #1"')
    expect(searchFieldsFrom(params)).toEqual(['tags'])
    expect(new URLSearchParams(videoSearch(params)).get('fields')).toBe('tags')
  })

  it('defaults to all fields and never allows an empty selection', () => {
    for (const value of ['', 'fields=', 'fields=unknown']) {
      expect(searchFieldsFrom(new URLSearchParams(value))).toEqual(['title', 'path', 'tags', 'markers'])
    }
    const single = new URLSearchParams('fields=tags&q=travel')
    expect(toggleSearchField(single, 'tags').toString()).toBe(single.toString())
  })

  it('preserves other filters, resets active search pagination and omits the default', () => {
    const original = new URLSearchParams('library=2&root=3&q=film&favorite=1&page=4')
    const changed = toggleSearchField(original, 'path')
    expect(changed.get('fields')).toBe('title,tags,markers')
    expect(changed.has('page')).toBe(false)
    expect(original.get('page')).toBe('4')
    expect(new URLSearchParams(videoSearch(changed)).get('fields')).toBe('title,tags,markers')
    expect(toggleSearchField(changed, 'path').toString()).toBe('library=2&root=3&q=film&favorite=1')
  })

  it('keeps a custom selection without filtering or repaging until a keyword is entered', () => {
    const browsing = new URLSearchParams('page=3')
    const changed = toggleSearchField(browsing, 'markers')
    expect(changed.get('fields')).toBe('title,path,tags')
    expect(videoSearch(changed)).toBe(videoSearch(browsing))
    changed.set('q', 'film')
    expect(videoSearch(changed)).toBe(
      videoSearch(new URLSearchParams('fields=path,tags,title,tags&q=film&page=3')),
    )
  })
})

describe('Library scopes', () => {
  it('keeps the marker filter with availability, search and pagination', () => {
    const params = new URLSearchParams('marked=1&available=1&library=4&q=trip&page=2')
    const request = new URLSearchParams(videoSearch(params))
    expect(request.get('marked')).toBe('1')
    expect(request.get('available')).toBe('1')
    expect(request.get('offset')).toBe('60')
    expect(withScope(params, { library: [], root: [] }).toString()).toBe('marked=1&available=1&q=trip')
  })
  it.each(['created', 'modified', 'added'])('keeps %s sorting and its direction across pages', (sort) => {
    for (const order of ['asc', 'desc']) {
      const params = new URLSearchParams({ sort, order, page: '2' })
      expect(sortFrom(params)).toBe(sort)
      expect(videoSearch(params)).toBe(`offset=60&order=${order}&sort=${sort}`)
    }
  })
  it('shows the newest additions first without changing the home URL', () => {
    const params = new URLSearchParams()
    expect(sortFrom(params)).toBe('added')
    expect(orderFrom(params)).toBe('desc')
    expect(videoSearch(params)).toBe('offset=0&order=desc&sort=added')
    expect(params.toString()).toBe('')
    expect(videoSearch(new URLSearchParams('sort=unknown&order=unknown'))).toBe(videoSearch(params))
  })
  it('keeps explicit sort choices when only one parameter is set', () => {
    expect(videoSearch(new URLSearchParams('order=asc'))).toBe('offset=0&order=asc&sort=added')
    expect(videoSearch(new URLSearchParams('sort=name'))).toBe('offset=0&order=desc&sort=name')
  })
  it('normalizes repeated IDs for the server and cache independently of the view', () => {
    const one = new URLSearchParams(
      'root=10&library=4&root=2&library=12&root=10&library=4&q=trip&sort=duration&favorite=1&page=3&view=grid',
    )
    const two = new URLSearchParams(
      'q=trip&library=12&library=4&root=2&root=10&sort=duration&favorite=1&view=list&page=3',
    )
    expect(videoSearch(one)).toBe(videoSearch(two))
    expect(new URLSearchParams(videoSearch(one)).getAll('root')).toEqual(['2', '10'])
    expect(new URLSearchParams(videoSearch(one)).getAll('library')).toEqual(['4', '12'])
    expect(new URLSearchParams(videoSearch(one)).get('offset')).toBe('120')
  })
  it('applies both scopes together, canonicalizes IDs and resets only pagination', () => {
    const original = new URLSearchParams(
      'library=2&root=3&root=5&q=sunset&favorite=1&available=1&sort=duration&order=desc&page=4&view=grid',
    )
    const changed = withScope(original, { library: ['11', '4', '11'], root: ['9', '3', '9'] })
    expect(changed.getAll('library')).toEqual(['4', '11'])
    expect(changed.getAll('root')).toEqual(['3', '9'])
    expect(changed.has('page')).toBe(false)
    expect(new URLSearchParams(videoSearch(changed)).get('offset')).toBe('0')
    expect(original.getAll('library')).toEqual(['2'])
    expect(original.getAll('root')).toEqual(['3', '5'])
    expect(original.get('page')).toBe('4')
    const foldersOnly = withScope(changed, { library: [], root: ['3'] })
    expect(foldersOnly.has('library')).toBe(false)
    expect(foldersOnly.getAll('root')).toEqual(['3'])
    const cleared = withScope(foldersOnly, { library: [], root: [] })
    expect(cleared.toString()).toBe('q=sunset&favorite=1&available=1&sort=duration&order=desc&view=grid')
    expect(new URLSearchParams(videoSearch(cleared)).get('offset')).toBe('0')
  })
  it.each(['library', 'root'] as const)('preserves stale %s IDs and rejects malformed selections', (key) => {
    for (const bad of ['', '0', '-1', '01', '1.2', '+3', '1e2', '1 ', '9223372036854775808']) {
      const params = new URLSearchParams()
      params.append(key, '1')
      params.append(key, bad)
      expect(scopeFrom(params, key).invalid).toBe(true)
      expect(new URLSearchParams(videoSearch(params)).getAll(key)).toContain(bad)
    }
    expect(scopeFrom(new URLSearchParams(key + '=9223372036854775807'), key)).toEqual({
      invalid: false,
      values: ['9223372036854775807'],
    })
  })
  it('submits all libraries, one library or one folder as distinct scan requests', () => {
    expect(scanBody({})).toStrictEqual({})
    expect(scanBody({ library: 2 })).toStrictEqual({ library_id: 2 })
    expect(scanBody({ root: 3 })).toStrictEqual({ root_id: 3 })
  })
})

describe('Library and folder picker', () => {
  const groups = catalog(
    [
      { id: 2, name: 'Movies', video_count: 0 },
      { id: 4, name: 'Movies', video_count: 10 },
      { id: 6, name: 'Shows', video_count: 0 },
    ],
    [
      {
        id: 3,
        name: 'Clips',
        library_id: 4,
        mount_path: '/media/film',
        video_count: 5,
        enabled: true,
        available: true,
      },
      {
        id: 5,
        name: 'Clips',
        library_id: 4,
        mount_path: '/media/films',
        video_count: 4,
        enabled: false,
        available: true,
      },
      {
        id: 7,
        name: 'Trailers',
        library_id: 4,
        mount_path: '/media/previews',
        video_count: 1,
        enabled: true,
        available: true,
      },
      {
        id: 9,
        name: 'Missing',
        library_id: 2,
        mount_path: '/media/archive',
        video_count: 0,
        enabled: true,
        available: false,
      },
    ],
  )
  const [archive, movies, empty] = groups

  it('disambiguates libraries and preserves folder names, counts and availability', () => {
    expect(groups.map(({ name }) => name)).toEqual(['Movies · #2', 'Movies · #4', 'Shows'])
    expect(archive.folders[0]).toMatchObject({ id: '9', count: 0, issue: 'unavailable' })
    expect(movies.count).toBe(10)
    expect(movies.folders[0]).toMatchObject({ id: '3', name: 'Clips', count: 5 })
    expect(movies.folders[1]).toMatchObject({ id: '5', name: 'Clips', count: 4, issue: 'disabled' })
    expect(empty.folders).toEqual([])
  })

  it('combines a whole library with individual folders from another library', () => {
    const selected = { library: ['2'], root: ['3'] }
    const state = scopeState(groups, selected)
    expect(state.folders).toEqual(new Set(['9', '3']))
    expect(state.libraryState(archive)).toBe(true)
    expect(state.libraryState(movies)).toBe('mixed')
    expect(state.libraryState(empty)).toBe(false)
    const allMovies = state.toggleLibrary(movies)
    expect(allMovies).toEqual({ library: ['2', '4'], root: [] })
    expect(scopeState(groups, allMovies).toggleLibrary(movies)).toEqual({ library: ['2'], root: [] })
    expect(selected).toEqual({ library: ['2'], root: ['3'] })
  })

  it('keeps explicit folder IDs even when they cover the entire library', () => {
    const selected = scopeState(groups, { library: [], root: [] }).toggleFolders(archive.folders)
    expect(withScope(new URLSearchParams(), selected).toString()).toBe('root=9')
    const state = scopeState(groups, selected)
    expect(state.libraryState(archive)).toBe(true)
    const both = state.toggleFolders(movies.folders)
    expect(both).toEqual({ library: [], root: ['9', '3', '5', '7'] })
    expect(scopeState(groups, both).toggleLibrary(movies)).toEqual(selected)
  })

  it('makes only the remaining folders explicit when unchecking one in a selected library', () => {
    const state = scopeState(groups, { library: ['2', '4'], root: ['5', '99'] })
    const next = state.toggleFolders([movies.folders[1]])
    expect(next.library).toEqual(['2'])
    expect(new Set(next.root)).toEqual(new Set(['3', '7', '99']))
    expect(scopeState(groups, next).libraryState(movies)).toBe('mixed')
  })

  it('matches library names, folder names and paths without filtering a matching library’s children', () => {
    expect(searchCatalog(groups, '  ').map(({ group }) => group)).toEqual(groups)
    expect(searchCatalog(groups, ' MOVIES ')).toEqual([
      { group: archive, folders: archive.folders },
      { group: movies, folders: movies.folders },
    ])
    expect(searchCatalog(groups, '/MEDIA/FILMS')).toEqual([{ group: movies, folders: [movies.folders[1]] }])
    expect(searchCatalog(groups, 'unknown')).toEqual([])
  })

  it('selects and clears only matching folders while keeping hidden selections', () => {
    const [{ folders }] = searchCatalog(groups, ' cLIps ')
    expect(folders.map((folder) => folder.id)).toEqual(['3', '5'])
    const state = scopeState(groups, { library: ['2'], root: ['3', '7'] })
    expect(state.checked(folders)).toBe('mixed')
    const checked = scopeState(groups, state.toggleFolders(folders))
    expect(checked.checked(folders)).toBe(true)
    expect(checked.libraryState(movies)).toBe(true)
    const cleared = checked.toggleFolders(folders)
    expect(cleared).toEqual({ library: ['2'], root: ['7'] })
    expect(scopeState(groups, cleared).checked(folders)).toBe(false)
  })
})
describe('Original time and protocol', () => {
  it('converts milliseconds without losing subsecond precision', () => {
    for (const v of [0, 1, 59999, 60000, 183250, 3000187, 360000000])
      expect(parseTime(clock(v, true))).toBe(v)
    for (const raw of ['00:60', '-1:00', '00:11.2222', '00:65:00', '']) expect(parseTime(raw)).toBe(-1)
  })
  it('includes the server origin for markers, positions and one-time HTTP retries', () => {
    const marker = { player: 'mpv', point: { marker_id: 7 } } as const
    expect(externalURL(42, marker, false, 'http://nas:8080')).toBe(
      'vidhutch://play?video_id=42&player=mpv&marker_id=7&server=http%3A%2F%2Fnas%3A8080',
    )
    expect(externalURL(42, marker, true, 'https://[::1]:8443')).toBe(
      'vidhutch://play?video_id=42&player=mpv&marker_id=7&via=http&server=https%3A%2F%2F%5B%3A%3A1%5D%3A8443',
    )
    const position = { player: 'vlc', point: { start_ms: 3000187 } } as const
    expect(externalURL(42, position, false, 'https://example.org/videos/42?marker=7#clip')).toBe(
      'vidhutch://play?video_id=42&player=vlc&start_ms=3000187&server=https%3A%2F%2Fexample.org',
    )
  })
  it('rejects non-web origins in launcher links', () => {
    const intent = { player: 'vlc', point: { start_ms: 0 } } as const
    for (const server of ['file:///D:/Videos', 'ftp://nas', 'null']) {
      expect(() => externalURL(1, intent, false, server)).toThrow(TypeError)
    }
  })
})
describe('Offline interface resources', () => {
  it('matches language preferences in priority order', () => {
    expect(matchLanguage(['de', 'zh-Hans-CN', 'en'])).toBe('zh-CN')
    expect(matchLanguage(['zh-SG'])).toBe('zh-CN')
    expect(matchLanguage(['zh-TW', 'en-AU', 'zh-CN'])).toBe('en')
    expect(matchLanguage([])).toBe('en')
  })
  it('includes all messages, named parameters and plural forms in both dictionaries', () => {
    const en = messages.en,
      cn = messages['zh-CN']
    expect(Object.keys(cn).sort()).toEqual(Object.keys(en).sort())
    const names = (s: string) => (s.match(/\{\w+\}/g) || []).sort()
    for (const key of Object.keys(en)) {
      expect(cn[key].trim(), key).not.toBe('')
      expect(names(cn[key]), key).toEqual(names(en[key]))
    }
    expect(translate('en', 'total', { count: 1 })).toBe('1 video')
    expect(translate('en', 'total', { count: 2 })).toBe('2 videos')
    expect(translate('en', 'filter.library.selected', { count: 1 })).toBe('1 library')
    expect(translate('en', 'filter.root.selected', { count: 3 })).toBe('3 folders')
    expect(translate('zh-CN', 'filter.library.selected', { count: 1 })).toBe(
      cn['filter.library.selected.other'].replace('{count}', '1'),
    )
    expect(translate('zh-CN', 'total', { count: 2 })).toBe(cn['total.other'].replace('{count}', '2'))
    expect(translate('zh-CN', 'error.unrecognized')).toBe(cn['error.generic'])
  })
})
