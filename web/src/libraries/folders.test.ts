import { describe, expect, it } from 'vitest'
import { folderPayload, fromRoot, localFilePrefix, newFolder, overlap, parseIgnorePatterns } from './folders'
import zh from './zh-CN.json'

describe('Media library folder drafts', () => {
  it('constructs a file URI from a Windows drive path without interpreting literal escapes', () => {
    expect(localFilePrefix('d:\\')).toBe('file:///D:/')
    expect(localFilePrefix('D:/Videos/')).toBe('file:///D:/Videos')
    expect(localFilePrefix("e:\\电影 #1\\A+B@%20 (Trailer's!)")).toBe(
      'file:///E:/%E7%94%B5%E5%BD%B1%20%231/A%2BB%40%2520%20%28Trailer%27s%21%29',
    )
  })

  it('offers no local shortcut for shares or paths without an absolute drive', () => {
    for (const path of [
      '/media',
      'D:Videos',
      'Videos',
      '\\\\nas\\films',
      '//nas/films',
      'D:/../clips',
      'D://clips',
    ]) {
      expect(localFilePrefix(path)).toBeUndefined()
    }
  })

  it('submits one glob per line, preserving case, internal spaces and glob syntax', () => {
    expect(parseIgnorePatterns('  *.tmp.mp4 \r\n \r\n **/Extra Clips/ \n电影/[a-z]?.mkv\n')).toEqual([
      '*.tmp.mp4',
      '**/Extra Clips/',
      '电影/[a-z]?.mkv',
    ])
    expect(parseIgnorePatterns(' \n\t\n')).toEqual([])
  })

  it('blocks duplicates, ancestors and descendants without blocking sibling names', () => {
    const paths = ['/media/film/', '/media/archive/2019']
    for (const path of ['/media', '/media/film', '/media/film/scenes', '/media/archive']) {
      expect(overlap(path, paths)).toBeTruthy()
    }
    for (const path of ['/media/films', '/media/archive/2019-edits', '/media/Film']) {
      expect(overlap(path, paths)).toBeUndefined()
    }
    expect(overlap('D:/media/one', ['d:\\Media\\One'])).toBeTruthy()
  })

  it.each([true, false])('submits new locations with include_subfolders=%s', (include_subfolders) => {
    const relative_path = zh['lib.folders'] + '/Clips #1%'
    const item = newFolder({
      path: '/media/' + relative_path,
      mount_id: 2,
      relative_path,
      include_subfolders,
    })
    expect(folderPayload(item)).toStrictEqual({
      name: 'Clips #1%',
      enabled: true,
      include_subfolders,
      mount_id: 2,
      relative_path,
      external_playback_prefix: null,
    })
    expect(folderPayload({ ...item, relative_path: '', path: '/media' }).relative_path).toBe('')
    expect(folderPayload({ ...item, prefix: '  file:///D:/Movies  ' }).external_playback_prefix).toBe(
      'file:///D:/Movies',
    )
  })

  it('updates an attached folder by stable ID without sending a new path or scan data', () => {
    const original = fromRoot({
      id: 8,
      library_id: 2,
      name: 'Trips',
      mount_path: '/media/trips',
      enabled: false,
      include_subfolders: false,
      available: false,
      video_count: 3,
      missing: 0,
      scan: null,
      last_scanned_at: null,
      external_playback_prefix: 'ftp://nas/family%20trips',
    })
    expect(folderPayload(original)).toStrictEqual({
      id: 8,
      name: 'Trips',
      enabled: false,
      include_subfolders: false,
      external_playback_prefix: 'ftp://nas/family%20trips',
    })
    expect(folderPayload({ ...original, include_subfolders: true }).include_subfolders).toBe(true)
  })
})
