import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router-dom'
import { ArrowDownWideNarrow, ArrowUpNarrowWide, Bookmark, ExternalLink, Search, X } from 'lucide-react'
import { clock, useData, useLibraries, useRoots, type Marker, type Page, type Root } from './api'
import { orderFrom, pageFrom, scopeFrom, withScope } from './filters'
import { ScopePicker } from './filters/ScopePicker'
import { useI18n, usePrefs } from './i18n'
import { LauncherHelp } from './LauncherHelp'
import { externalURL, type Intent } from './markers'
import { Button, Input, Loading, Menu, MenuAction, Pager, Problem, Select } from './ui'
import './filters.css'
import './organize/markers.css'

type Entry = Omit<Marker, 'updated_at'> & {
  video_id: number
  title: string
  media_root_id: number
  library_name: string
  created_at: number
  duration_ms: number | null
  status: string
}

const sorts = ['added', 'name', 'video', 'position']
const limit = 60

export default function MarkerBrowser() {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const library = scopeFrom(params, 'library')
  const root = scopeFrom(params, 'root')
  const selection = { library: library.values, root: root.values }
  const invalid = library.invalid || root.invalid
  const sort = sorts.find((key) => key === params.get('sort')) ?? 'added'
  const order = orderFrom(params)
  const query = params.get('q') ?? ''
  const filtered = !!(query || library.values.length || root.values.length)
  const page = pageFrom(params)
  const [draft, setDraft] = useState(query)
  const [composing, setComposing] = useState(false)
  const [help, showHelp] = useState(false)
  const libraries = useLibraries()
  const roots = useRoots()
  const search = withScope(
    new URLSearchParams({ q: query, sort, order, limit: String(limit), offset: String((page - 1) * limit) }),
    selection,
  )
  const markers = useData<Page<Entry>>('/markers?' + search, !invalid)
  const { data } = markers
  const error = markers.error || roots.error || libraries.error

  function change(key: string, value: string, replace = false) {
    const next = new URLSearchParams(params)
    if (key !== 'page') next.delete('page')
    if (value) next.set(key, value)
    else next.delete(key)
    setParams(next, { replace })
  }
  useEffect(() => setDraft(query), [query])
  useEffect(() => {
    if (composing || draft === query) return
    const timer = window.setTimeout(() => change('q', draft, true), 250)
    return () => window.clearTimeout(timer)
  }, [draft, query, composing, params])
  useEffect(() => {
    if (data && page > 1 && (page - 1) * limit >= data.total)
      change('page', String(Math.max(1, Math.ceil(data.total / limit))), true)
  }, [data, page])

  return (
    <section className="page library marker-browser">
      <header className="heading">
        <h1>{t('markers')}</h1>
        {data && <span className="count">{t('browseMarkers.count', { count: data.total })}</span>}
      </header>
      <div className="toolbar">
        <ScopePicker
          libraries={libraries.data ?? []}
          roots={roots.data ?? []}
          selection={selection}
          onApply={(value) => setParams(withScope(params, value))}
        />
        <div className="search field">
          <Search />
          <Input
            value={draft}
            placeholder={t('browseMarkers.search')}
            aria-label={t('browseMarkers.search')}
            onCompositionStart={() => setComposing(true)}
            onCompositionEnd={() => setComposing(false)}
            onChange={(e) => setDraft(e.target.value)}
          />
          {draft && (
            <Button variant="ghost" className="icon" aria-label={t('clear')} onClick={() => setDraft('')}>
              <X />
            </Button>
          )}
        </div>
        <div className="scope-tools">
          <div className="segment">
            <Select
              label={t('sort')}
              value={sort}
              items={sorts.map((value) => ({ value, label: t('browseMarkers.' + value) }))}
              onChange={(value) => change('sort', value)}
            />
            <Button
              className="icon"
              title={t(order)}
              aria-label={t(order)}
              onClick={() => change('order', order === 'desc' ? 'asc' : 'desc')}
            >
              {order === 'desc' ? <ArrowDownWideNarrow /> : <ArrowUpNarrowWide />}
            </Button>
          </div>
        </div>
      </div>
      <Problem
        error={error}
        retry={() => {
          if (!invalid) void markers.refetch()
          void roots.refetch()
          void libraries.refetch()
        }}
      />
      {invalid ? (
        <div className="notice warning" role="alert">
          {t('filter.invalid')}
        </div>
      ) : !data || roots.isPending ? (
        !error && <Loading />
      ) : data.items.length ? (
        <>
          <MarkerGrid items={data.items} roots={roots.data ?? []} showHelp={() => showHelp(true)} />
          <Pager allowJump total={data.total} page={page} setPage={(n) => change('page', String(n))} />
        </>
      ) : (
        <div className="empty">
          <Bookmark className="muted" size={36} />
          <h2>{t(filtered ? 'browseMarkers.noneFound' : 'noMarkers')}</h2>
          {filtered ? (
            <Button
              onClick={() => {
                setDraft('')
                setParams({ sort, order })
              }}
            >
              {t('clearFilters')}
            </Button>
          ) : (
            <>
              <p>{t('browseMarkers.empty')}</p>
              <Link className="btn" to="/">
                {t('view')}
              </Link>
            </>
          )}
        </div>
      )}
      <LauncherHelp open={help} onClose={() => showHelp(false)} />
    </section>
  )
}

const scrollPositions = new Map<string, number>()

function MarkerGrid({ items, roots, showHelp }: { items: Entry[]; roots: Root[]; showHelp: () => void }) {
  const { t, date, locale } = useI18n()
  const day = new Intl.DateTimeFormat(locale, { dateStyle: 'short' })
  const loc = useLocation()
  const scroll = useRef<HTMLDivElement>(null)
  const byID = new Map(roots.map((root) => [root.id, root]))
  const state = { from: loc.pathname + loc.search }
  const pref = usePrefs()
  const players: Intent['player'][] = pref.player === 'vlc' ? ['vlc', 'mpv'] : ['mpv', 'vlc']
  function launch(marker: Entry, player: Intent['player'], http = false) {
    pref.update({ player })
    window.location.assign(externalURL(marker.video_id, { player, point: { marker_id: marker.id } }, http))
  }
  useLayoutEffect(() => {
    const node = scroll.current!
    node.scrollTop = scrollPositions.get(loc.key) ?? 0
    return () => {
      if (scrollPositions.size >= 50) scrollPositions.delete(scrollPositions.keys().next().value!)
      scrollPositions.set(loc.key, node.scrollTop)
    }
  }, [loc.key])
  return (
    <div className="results" ref={scroll}>
      <div className="marker-grid">
        {items.map((m) => {
          const root = byID.get(m.media_root_id)
          const issue = !root?.available
            ? 'filter.unavailable'
            : !root.enabled
              ? 'off'
              : m.status !== 'ready'
                ? m.status
                : !m.duration_ms || m.position_ms >= m.duration_ms
                  ? 'error.out_of_range'
                  : null
          const time = clock(m.position_ms, true)
          return (
            <article key={m.id} className="video-item">
              <Link
                className="caption open-video"
                to={'/videos/' + m.video_id + '?marker=' + m.id}
                state={state}
                aria-label={m.name + ' · ' + m.title + ' · ' + time}
              >
                <h3 className="truncate" title={m.name}>
                  {m.name}
                </h3>
                <div className="meta">
                  <span className="truncate" title={m.title}>
                    {m.title}
                  </span>
                </div>
                <div className="meta">
                  <span className="truncate" title={m.library_name}>
                    {m.library_name}
                  </span>
                  <time title={date(m.created_at)}>{day.format(m.created_at)}</time>
                </div>
              </Link>
              <div className="poster">
                <MarkerImage key={m.thumbnail_url} src={m.thumbnail_url} />
                {issue && <span className="stamp left">{t(issue)}</span>}
                <time className="stamp">{time}</time>
              </div>
              <Menu
                trigger={
                  <Button
                    className="icon small self-start relative z-10"
                    variant="ghost"
                    disabled={!!issue}
                    aria-label={t('openExternal') + ' · ' + m.name}
                    title={t('openExternal')}
                  >
                    <ExternalLink />
                  </Button>
                }
              >
                {players.map((player) => (
                  <div key={player}>
                    <MenuAction onSelect={() => launch(m, player)}>
                      {t(player)} · {t('fromMarker')}
                    </MenuAction>
                    <MenuAction onSelect={() => launch(m, player, true)}>
                      {t(player)} · {t('http')}
                    </MenuAction>
                    <div className="separator" />
                  </div>
                ))}
                <MenuAction onSelect={showHelp}>{t('trouble')}</MenuAction>
              </Menu>
            </article>
          )
        })}
      </div>
    </div>
  )
}

function MarkerImage({ src }: { src: string | null }) {
  const [broken, setBroken] = useState(false)
  return src && !broken ? (
    <img src={src} loading="lazy" alt="" onError={() => setBroken(true)} />
  ) : (
    <Bookmark size={26} />
  )
}
