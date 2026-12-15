import { useState, useEffect, useLayoutEffect, useRef } from 'react'
import { Link, useSearchParams, useLocation } from 'react-router-dom'
import {
  ArrowDownWideNarrow,
  ArrowUpNarrowWide,
  CirclePlay,
  Heart,
  LayoutGrid,
  List,
  Scaling,
  Search,
  SlidersHorizontal,
  Video as VideoIcon,
  X,
  Bookmark,
  FolderOpen,
  LoaderCircle,
  ZoomIn,
} from 'lucide-react'
import { useVirtualizer } from '@tanstack/react-virtual'
import { type CardSize, usePrefs, useI18n } from './i18n'
import { type Item, type Page, clock, pathOf, useData, useSummary, useLibraries, useRoots } from './api'
import { Button, Input, Select, Menu, MenuCheckbox, Loading, Pager, Problem } from './ui'
import { ScopePicker } from './filters/ScopePicker'
import { ResolutionFilter } from './filters/ResolutionFilter'
import { Advanced } from './filters/Advanced'
import { Collections } from './filters/Collections'
import { useBulkEdit } from './BulkEdit'
import { type ThumbnailImage, useThumbnailImage, useThumbnailPreview } from './ThumbnailPreview'
import {
  advancedKeys,
  orderFrom,
  pageFrom,
  resolutionFiltersFrom,
  scopeFrom,
  searchFields,
  searchFieldsFrom,
  sortFrom,
  toggleSearchField,
  withResolutions,
  withScope,
  videoSearch,
  videoSorts,
} from './filters'
import artwork from './archive.svg'
import './filters.css'
import './filters/organizer.css'

type VideoPage = Page<Item> & { search_terms?: string[] }

const cardSizes: Record<CardSize, { columnOffset: number; maxWidth?: number }> = {
  smaller: { columnOffset: 2 },
  small: { columnOffset: 1 },
  medium: { columnOffset: 0 },
  large: { columnOffset: -1, maxWidth: 512 },
  larger: { columnOffset: -2, maxWidth: 640 },
}

function useNarrowToolbar() {
  const [narrow, setNarrow] = useState(false)
  useLayoutEffect(() => {
    const media = window.matchMedia('(max-width: 760px)')
    const update = () => setNarrow(media.matches)
    update()
    media.addEventListener('change', update)
    return () => media.removeEventListener('change', update)
  }, [])
  return narrow
}

export default function Home() {
  const { t, locale } = useI18n()
  const [params, setParams] = useSearchParams()
  const pref = usePrefs()
  const view = params.get('view') || pref.view
  const narrow = useNarrowToolbar()
  const canSizeCards = view === 'grid' && !narrow
  const cardSize = canSizeCards && Object.hasOwn(cardSizes, pref.cardSize) ? pref.cardSize : 'medium'
  const query = params.get('q') || '',
    favorite = params.get('favorite') === '1',
    available = params.get('available') === '1',
    marked = params.get('marked') === '1',
    order = orderFrom(params),
    page = pageFrom(params)
  const fields = searchFieldsFrom(params)
  const resolutions = resolutionFiltersFrom(params)
  const customFields = fields.length !== searchFields.length
  const searchLabel = customFields
    ? t('filter.searchIn', {
        fields: new Intl.ListFormat(locale).format(fields.map((field) => t(field).toLowerCase())),
      })
    : t('search')
  const library = scopeFrom(params, 'library'),
    root = scopeFrom(params, 'root')
  const invalid = library.invalid || root.invalid
  const hasScope = library.values.length > 0 || root.values.length > 0
  const scope = videoSearch(params)
  const [draft, setDraft] = useState(query),
    [composing, compose] = useState(false)
  const { data: summary } = useSummary()
  const rootsQuery = useRoots(),
    librariesQuery = useLibraries()
  const roots = rootsQuery.data ?? [],
    libraries = librariesQuery.data ?? []
  const selection = { library: library.values, root: root.values }
  const applyScope = (value: typeof selection) => {
    const next = withScope(params, value)
    const changed = (['library', 'root'] as const).some((key) => {
      const ids = next.getAll(key)
      return ids.length !== selection[key].length || ids.some((id, index) => id !== selection[key][index])
    })
    if (changed) setParams(next)
  }
  const videos = useData<VideoPage>('/videos?' + scope, !invalid)
  const results = videos.data
  const change = (key: string, val: string, replace = false) => {
    const next = new URLSearchParams(params)
    if (key !== 'view' && key !== 'page') next.delete('page')
    if (val) next.set(key, val)
    else next.delete(key)
    setParams(next, { replace })
  }
  useEffect(() => setDraft(query), [query])
  useEffect(() => {
    if (!composing && draft !== query) {
      const timer = setTimeout(() => change('q', draft, true), 250)
      return () => clearTimeout(timer)
    }
  }, [draft, composing, query, params])
  useEffect(() => {
    if (results && page > 1 && (page - 1) * 60 >= results.total)
      change('page', String(Math.max(1, Math.ceil(results.total / 60))), true)
  }, [results, page])
  const reset = () => {
    const next = new URLSearchParams(params)
    for (const key of [
      'root',
      'library',
      'page',
      'q',
      'fields',
      'favorite',
      'available',
      'marked',
      'resolution',
      ...advancedKeys,
    ])
      next.delete(key)
    setDraft('')
    setParams(next)
  }
  const narrowed = !!(
    query ||
    favorite ||
    available ||
    marked ||
    resolutions.length ||
    advancedKeys.some((k) => params.has(k))
  )
  const hasFilters = hasScope || narrowed
  const canScan =
    (summary?.eligible ?? roots.filter((folder) => folder.enabled && folder.available).length) > 0
  const empty = narrowed
    ? 'noneFound'
    : hasScope
      ? 'filter.emptyScope'
      : summary?.scanning
        ? 'scanning'
        : !libraries.length
          ? 'filter.firstLibrary'
          : !roots.length
            ? 'filter.firstFolder'
            : !canScan
              ? 'filter.noneEligible'
              : 'filter.notScanned'
  const loadingFilters = rootsQuery.isPending || librariesQuery.isPending
  return (
    <section className="page library video-library">
      <header className="heading">
        <h1>{t('home')}</h1>
        {results && !invalid && <span className="count">{t('total', { count: results.total })}</span>}
        <Collections params={params} disabled={invalid || query !== draft} />
      </header>
      <div className="toolbar">
        <ScopePicker libraries={libraries} roots={roots} selection={selection} onApply={applyScope} />
        <div className="search field">
          <Search />
          <Input
            value={draft}
            onCompositionStart={() => compose(true)}
            onCompositionEnd={() => compose(false)}
            onChange={(e) => setDraft(e.target.value)}
            placeholder={searchLabel}
            aria-label={searchLabel}
          />
          {draft && (
            <Button variant="ghost" className="icon" aria-label={t('clear')} onClick={() => setDraft('')}>
              <X />
            </Button>
          )}
          <Menu
            trigger={
              <Button
                variant="ghost"
                className="icon search-fields"
                aria-label={t('filter.searchFields')}
                title={t('filter.searchFields')}
                aria-pressed={customFields}
              >
                <SlidersHorizontal />
              </Button>
            }
          >
            <div className="search-fields-menu">
              <div className="muted px-3 py-2">{t('filter.searchFields')}</div>
              {searchFields.map((field) => (
                <MenuCheckbox
                  key={field}
                  text={t(field)}
                  checked={fields.includes(field)}
                  disabled={fields.length === 1 && fields.includes(field)}
                  onChange={() => setParams(toggleSearchField(params, field))}
                >
                  {t(field)}
                </MenuCheckbox>
              ))}
            </div>
          </Menu>
        </div>
        <div className="scope-tools">
          <Button
            aria-label={t('favorite')}
            title={t('favorite')}
            className="icon"
            aria-pressed={favorite}
            onClick={() => change('favorite', favorite ? '' : '1')}
          >
            <Heart fill={favorite ? 'currentColor' : 'none'} />
          </Button>
          <Button
            aria-label={t('filter.available')}
            title={t('filter.available')}
            className="icon"
            aria-pressed={available}
            onClick={() => change('available', available ? '' : '1')}
          >
            <CirclePlay />
          </Button>
          <Button
            aria-label={t('filter.marked')}
            title={t('filter.marked')}
            className="icon"
            aria-pressed={marked}
            onClick={() => change('marked', marked ? '' : '1')}
          >
            <Bookmark fill={marked ? 'currentColor' : 'none'} />
          </Button>
          <ResolutionFilter
            selected={resolutions}
            onChange={(bands) => setParams(withResolutions(params, bands))}
          />
          <Advanced params={params} onApply={setParams} />
          <div className="segment">
            <Select
              label={t('sort')}
              value={sortFrom(params)}
              items={videoSorts.map((value) => ({ value, label: t(value) }))}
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
          {canSizeCards && (
            <Select
              className="card-size"
              label={t('cardSize')}
              icon={Scaling}
              value={cardSize}
              items={Object.keys(cardSizes).map((value) => ({ value, label: t('cardSize.' + value) }))}
              onChange={(value) => pref.update({ cardSize: value as CardSize })}
            />
          )}
          <div className="segment views">
            {(['grid', 'list'] as const).map((mode) => (
              <Button
                key={mode}
                aria-label={t(mode)}
                title={t(mode)}
                className="icon"
                aria-pressed={view === mode}
                onClick={() => {
                  pref.update({ view: mode })
                  change('view', mode)
                }}
              >
                {mode === 'grid' ? <LayoutGrid /> : <List />}
              </Button>
            ))}
          </div>
        </div>
      </div>
      <Problem
        error={videos.error || rootsQuery.error || librariesQuery.error}
        retry={() => {
          if (!invalid) void videos.refetch()
          void rootsQuery.refetch()
          void librariesQuery.refetch()
        }}
      />
      {invalid ? (
        <div className="notice warning" role="alert">
          {t('filter.invalid')}
          <Link className="accent" to="/libraries">
            {t('filter.manage')}
          </Link>
        </div>
      ) : !results || loadingFilters ? (
        !videos.error && <Loading />
      ) : results.items.length ? (
        <>
          <BrowserRows
            key={scope}
            view={view}
            cardSize={cardSize}
            items={results.items}
            markerTerms={
              fields.includes('markers') ? results.search_terms?.map((term) => term.toLowerCase()) : undefined
            }
          />
          <Pager allowJump page={page} total={results.total} setPage={(n) => change('page', String(n))} />
        </>
      ) : (
        <div className="empty">
          <img src={artwork} alt="" />
          <h2>{t(empty)}</h2>
          {!hasFilters && !summary?.scanning && <p>{t(empty + '.help')}</p>}
          {hasFilters ? (
            <Button onClick={() => reset()}>{t('clearFilters')}</Button>
          ) : summary?.scanning ? (
            <Link className="accent" to="/tasks?tab=scans">
              {t('discovered', { count: summary.discovered })}
            </Link>
          ) : null}
          <Link className={hasFilters ? 'accent' : 'btn primary'} to="/libraries">
            {!hasFilters && <FolderOpen />}
            {t('filter.manage')}
          </Link>
        </div>
      )}
    </section>
  )
}
type Anchor = { id: number; index: number; offset: number }
const positions = new Map<string, Anchor>()
function BrowserRows({
  items,
  view,
  cardSize,
  markerTerms,
}: {
  items: Item[]
  view: string
  cardSize: CardSize
  markerTerms?: string[]
}) {
  const { t, size } = useI18n()
  const scroll = useRef<HTMLDivElement>(null)
  const loc = useLocation()
  // A fresh card link starts at the top even if its URL has been visited
  // before. Only view switches and resizes reuse this component's anchor.
  const last = useRef<Anchor | undefined>(undefined)
  const [width, setWidth] = useState(0)
  const preview = useThumbnailPreview()
  const list = view === 'list'
  const bulk = useBulkEdit(items, list)
  const mediumCols = Math.floor((width + 18) / 262)
  const cols = list ? 1 : Math.max(1, mediumCols + cardSizes[cardSize].columnOffset)
  // Keep the two largest sizes distinct even when both fit only one column.
  const maxWidth = cols === 1 ? cardSizes[cardSize].maxWidth : undefined
  const cardWidth = maxWidth ? Math.min(width, maxWidth) : (width - 18 * (cols - 1)) / cols
  const height = list ? 56 : Math.ceil((cardWidth * 9) / 16) + 86
  const rows = useVirtualizer({
    count: Math.ceil(items.length / cols),
    getScrollElement: () => scroll.current,
    estimateSize: () => height,
    getItemKey: (i) => items[i * cols].id,
    overscan: 2,
  })
  useLayoutEffect(() => {
    const node = scroll.current!
    const watch = new ResizeObserver(() => setWidth(node.clientWidth))
    watch.observe(node)
    setWidth(node.clientWidth)
    return () => watch.disconnect()
  }, [])
  useLayoutEffect(() => {
    const node = scroll.current!
    if (!width) return
    rows.measure()
    const remember = (index: number, offset: number) => {
      if (!items[index]) return
      last.current = { id: items[index].id, index, offset }
      positions.set(loc.key, last.current)
    }
    const anchor = positions.get(loc.key) ?? last.current
    let restoredTop: number | undefined
    if (anchor) {
      const found = items.findIndex((x) => x.id === anchor.id)
      const index = found < 0 ? Math.min(anchor.index, items.length - 1) : found
      node.scrollTop = Math.floor(index / cols) * height + Math.min(anchor.offset, height - 1)
      restoredTop = node.scrollTop
      remember(index, anchor.offset)
    }
    const onScroll = () => {
      // A sidebar resize can reflow the anchor into a different column or
      // temporarily clamp the offset. Only a new scroll should replace it.
      if (node.scrollTop === restoredTop) return
      restoredTop = undefined
      remember(Math.floor(node.scrollTop / height) * cols, node.scrollTop % height)
    }
    if (!anchor) onScroll()
    node.addEventListener('scroll', onScroll)
    return () => {
      node.removeEventListener('scroll', onScroll)
    }
  }, [width, height, loc.key, cols, view, items])
  const results = (
    <div className={list ? 'results compact-list' : 'results'} ref={scroll}>
      <div className="relative mx-auto" style={{ height: rows.getTotalSize(), maxWidth }}>
        {rows.getVirtualItems().map((row) => (
          <div
            className="video-row"
            key={row.key}
            style={{
              transform: `translateY(${row.start}px)`,
              gridTemplateColumns: `repeat(${cols},minmax(0,1fr))`,
            }}
          >
            {items.slice(row.index * cols, (row.index + 1) * cols).map((v) => {
              const mark =
                markerTerms &&
                v.markers.find((m) => {
                  const name = m.name.toLowerCase()
                  return markerTerms.some((term) => name.includes(term))
                })
              const state = { from: loc.pathname + loc.search }
              const tags = v.tags.join(' · ')
              const issue = !v.enabled
                ? 'off'
                : !v.available
                  ? 'filter.unavailable'
                  : v.status !== 'ready'
                    ? v.status
                    : null
              return (
                <article key={v.id} className={list ? 'video-item list-item video-columns' : 'video-item'}>
                  {bulk?.checkbox(v)}
                  <div className="caption">
                    <Link to={'/videos/' + v.id} state={state} className="open-video" aria-label={v.title}>
                      <h3 className="truncate" title={v.title}>
                        {v.title}
                      </h3>
                      {list && !mark && (
                        <div className="meta">
                          {issue && <span className="warning">{t(issue)}</span>}
                          <span className="truncate compact-path" title={pathOf(v)}>
                            {v.root_name} / {v.relative_path}
                          </span>
                          {tags && <span className="truncate compact-inline-tags">{tags}</span>}
                        </div>
                      )}
                      {!list && !mark && (
                        <div className="meta">
                          {v.width && v.height ? <span>{Math.min(v.width, v.height)}p</span> : null}
                          <span>{size(v.size_bytes)}</span>
                          {tags && (
                            <span className="truncate" title={tags}>
                              {tags}
                            </span>
                          )}
                        </div>
                      )}
                    </Link>
                    {mark && (
                      <div className="meta">
                        {list && issue && <span className="warning">{t(issue)}</span>}
                        <Link to={`/videos/${v.id}?marker=${mark.id}`} state={state} className="hit">
                          <Bookmark size={13} />
                          {clock(mark.position_ms, true)} · {mark.name}
                        </Link>
                      </div>
                    )}
                  </div>
                  <div className="poster">
                    <Thumbnail key={v.thumbnail_url} video={v} preview={preview.show} />
                    {!list && issue && <span className="stamp left">{t(issue)}</span>}
                    {!list && <span className="stamp">{clock(v.duration_ms)}</span>}
                  </div>
                  {list && (
                    <>
                      <div className="compact-tags truncate" title={tags}>
                        {tags}
                      </div>
                      <span className="compact-resolution">
                        {v.width && v.height ? v.width + ' × ' + v.height : '—'}
                      </span>
                      <span className="compact-size">{size(v.size_bytes)}</span>
                      <time>{clock(v.duration_ms)}</time>
                    </>
                  )}
                  {v.is_favorite && (
                    <Heart size={17} fill="currentColor" className="favorite" aria-label={t('favorited')} />
                  )}
                </article>
              )
            })}
          </div>
        ))}
      </div>
      {preview.dialog}
    </div>
  )
  return (
    <>
      {bulk?.bar}
      {results}
    </>
  )
}
function Thumbnail({ video: v, preview }: { video: Item; preview: (image: ThumbnailImage) => void }) {
  const { t } = useI18n()
  const { image, thumbnail } = useThumbnailImage(v, 'card')
  if (image)
    return (
      <>
        {image}
        {thumbnail && (
          <Button
            variant="bare"
            className="thumbnail-zoom"
            aria-label={t('previewThumbnail')}
            title={t('previewThumbnail')}
            aria-haspopup="dialog"
            onClick={() => preview(thumbnail)}
          >
            <ZoomIn size={18} />
          </Button>
        )}
      </>
    )
  if (v.thumbnail_status === 'queued' || v.thumbnail_status === 'running')
    return <LoaderCircle className="animate-spin" aria-label={t('pending')} />
  return <VideoIcon size={28} />
}
