import { QueryObserver, type QueryFunction } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import { cache, refresh } from './api'

const stop: (() => void)[] = []
afterEach(() => {
  for (const unsubscribe of stop.splice(0)) unsubscribe()
  cache.clear()
  vi.useRealTimers()
})

function watch(path: string, queryFn: QueryFunction<number>, initialData?: number) {
  const observer = new QueryObserver(cache, {
    queryKey: ['server', path],
    queryFn,
    initialData,
    retry: false,
  })
  stop.push(observer.subscribe(() => {}))
  return () => observer.getCurrentResult().data
}

it('finishes slow refreshes and coalesces newer events without delaying other queries', async () => {
  vi.useFakeTimers()
  const signals: AbortSignal[] = []
  const videos = watch(
    '/videos?limit=60',
    async ({ signal }) => {
      const version = signals.push(signal)
      await new Promise((resolve) => setTimeout(resolve, 750))
      return version
    },
    0,
  )
  const summary = vi.fn(async () => 1)
  watch('/summary', summary, 0)

  const first = refresh(['queue'])
  await vi.advanceTimersByTimeAsync(500)
  const write = refresh(['catalog']).then(videos)
  const event = refresh(['queue'])
  expect(signals).toHaveLength(1)
  expect(summary).toHaveBeenCalledTimes(2)
  await vi.advanceTimersByTimeAsync(250)
  await first
  expect(videos()).toBe(1)
  expect(signals).toHaveLength(2)

  // A write waits for the fetch started after its commit, not a later event.
  const last = refresh(['queue'])
  await vi.advanceTimersByTimeAsync(750)
  expect(await write).toBe(2)
  await event
  expect(videos()).toBe(2)
  await vi.advanceTimersByTimeAsync(750)
  await last
  expect(videos()).toBe(3)
  expect(signals).toHaveLength(3)
  expect(signals.some((s) => s.aborted)).toBe(false)
})

it('rechecks a first load if it fails after an event', async () => {
  const fetch = vi.fn().mockRejectedValueOnce(new Error('network')).mockResolvedValue(2)
  const library = watch('/libraries/1', fetch)
  await refresh(['catalog'])
  expect(library()).toBe(2)
  expect(fetch).toHaveBeenCalledTimes(2)
})

it('limits events to affected queries and refreshes everything on reconnect', async () => {
  const paths = ['/settings', '/playback/sessions', '/roots', '/roots/1/candidate?path=x', '/mounts']
  const calls: string[] = []
  for (const path of paths) watch(path, async () => calls.push(path), 0)
  cache.setQueryData(['server', '/videos/1'], {})
  await refresh(['settings', 'playback'])
  expect(calls.splice(0)).toEqual(paths.slice(0, 2))
  expect(cache.getQueryData(['server', '/videos/1'])).toBeDefined()
  await refresh(['queue'])
  expect(calls.splice(0)).toEqual(['/roots'])
  expect(cache.getQueryData(['server', '/videos/1'])).toBeUndefined()
  await refresh()
  expect(calls).toEqual(paths)
})
