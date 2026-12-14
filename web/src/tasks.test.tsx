import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router-dom'
import { expect, it } from 'vitest'
import Tasks from './tasks'
import { translate, usePrefs } from './i18n'

function history(tab: 'queue' | 'scans', detail: string | null) {
  const client = new QueryClient()
  const scans = tab === 'scans'
  const item = {
    id: 1,
    status: 'failed',
    ...(scans ? { job_id: 5 } : { type: 'thumbnail', attempts: 1 }),
    error_message: scans ? 'root_unavailable' : 'thumbnail_failed',
    error_detail: detail,
  }
  const path = (scans ? '/scan-runs' : '/jobs') + '?limit=30&offset=0'
  client.setQueryData(['server', path], { items: [item], total: 1 })
  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={['/tasks?tab=' + tab]}>
        <Tasks />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

it.each(['queue', 'scans'] as const)('shows collapsed, escaped diagnostics in %s', (tab) => {
  const html = history(tab, 'FFmpeg\n<bad input> & more')
  expect(html).toContain('<details')
  expect(html).not.toMatch(/<details[^>]*\bopen\b/)
  expect(html).toContain(translate(usePrefs.getState().locale, 'errorDetails'))
  expect(html).toContain('FFmpeg\n&lt;bad input&gt; &amp; more')
})

it('shows just the localized error when there is no diagnostic output', () => {
  const html = history('queue', null)
  expect(html).toContain(translate(usePrefs.getState().locale, 'error.thumbnail_failed'))
  expect(html).not.toContain('<details')
})
