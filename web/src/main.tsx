import { lazy, Suspense, useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, NavLink, Navigate, Route, Routes } from 'react-router-dom'
import { QueryClientProvider } from '@tanstack/react-query'
import {
  Clapperboard,
  Bookmark,
  Copy,
  FolderClosed,
  ListChecks,
  PanelLeftClose,
  PanelLeftOpen,
  Settings2,
  Tags as TagsIcon,
} from 'lucide-react'
import '@fontsource-variable/inter'
import './style.css'
import './panels.css'
import { cache, refresh, useSummary } from './api'
import { useI18n, usePrefs } from './i18n'
import { Loading } from './ui'
import Home from './library'
import { CollectionLinks } from './filters/Collections'
const Detail = lazy(() => import('./detail'))
const MarkerBrowser = lazy(() => import('./markerBrowser'))
const Duplicates = lazy(() => import('./duplicates'))
const Libraries = lazy(() => import('./libraries'))
const Tags = lazy(() => import('./tags'))
const Tasks = lazy(() => import('./tasks'))
const Settings = lazy(() => import('./settings'))
function App() {
  const { locale, t } = useI18n()
  const collapsed = usePrefs((s) => s.sidebarCollapsed)
  const showCollectionsInSidebar = usePrefs((s) => s.showCollectionsInSidebar)
  const update = usePrefs((s) => s.update)
  const toggleLabel = t(collapsed ? 'expandSidebar' : 'collapseSidebar')
  const [online, setOnline] = useState(true)
  const { data } = useSummary()
  const issues = (data?.failed || 0) + (data?.awaiting || 0)
  useEffect(() => {
    document.documentElement.lang = locale
    document.title = t('brand')
  }, [locale])
  useEffect(() => {
    // A language change in another tab can reach an open modal
    // without moving focus or remounting its editor.
    const syncPreferences = (event: StorageEvent) => {
      if (event.key === usePrefs.persist?.getOptions().name && event.newValue) {
        void usePrefs.persist.rehydrate()
      }
    }
    window.addEventListener('storage', syncPreferences)
    return () => window.removeEventListener('storage', syncPreferences)
  }, [])
  useEffect(() => {
    const stream = new EventSource('/api/events')
    stream.onmessage = (event) => {
      setOnline(true)
      void refresh(JSON.parse(event.data).resources)
    }
    stream.onerror = () => setOnline(false)
    return () => stream.close()
  }, [])
  useEffect(() => {
    if (!online) {
      const timer = setInterval(refresh, 10000)
      return () => clearInterval(timer)
    }
  }, [online])
  return (
    <div className={collapsed ? 'shell sidebar-collapsed' : 'shell'}>
      <aside>
        <NavLink className="brand" to="/" end aria-label={t('brand')}>
          <svg viewBox="0 0 36 36" aria-hidden="true">
            <path
              fill="currentColor"
              d="M3 10a4 4 0 0 1 4-4h8l4 4h10a4 4 0 0 1 4 4v13a4 4 0 0 1-4 4H7a4 4 0 0 1-4-4Z"
            />
            <path fill="#181613" d="M15 15Q15 14 16 14.5L24 19Q25 20 24 20.5L16 25Q15 25.5 15 24.5Z" />
          </svg>
          <strong>{t('brand')}</strong>
        </NavLink>
        <nav>
          {(
            [
              ['/', 'home', Clapperboard],
              ['/libraries', 'libraries', FolderClosed],
              ['/markers', 'markers', Bookmark],
              ['/tags', 'tags', TagsIcon],
              ['/duplicates', 'duplicates', Copy],
              ['/tasks', 'tasks', ListChecks],
            ] as const
          ).map(([url, label, Icon]) => (
            <NavLink key={url} to={url} end aria-label={t(label)} title={t(label)}>
              <Icon />
              <span>{t(label)}</span>
              {url === '/tasks' && !!(data?.running || issues) && (
                <b className={issues ? 'accent' : ''}>
                  {[data?.running ? '▶ ' + data.running : '', issues ? '! ' + issues : '']
                    .filter(Boolean)
                    .join(' ')}
                </b>
              )}
            </NavLink>
          ))}
          {showCollectionsInSidebar && <CollectionLinks />}
          <div className="sidebar-end">
            <button
              type="button"
              className="sidebar-toggle"
              aria-expanded={!collapsed}
              aria-label={toggleLabel}
              title={toggleLabel}
              onClick={() => update({ sidebarCollapsed: !collapsed })}
            >
              {collapsed ? <PanelLeftOpen /> : <PanelLeftClose />}
              <span>{t('collapseSidebar')}</span>
            </button>
            <NavLink to="/settings" end aria-label={t('settings')} title={t('settings')}>
              <Settings2 />
              <span>{t('settings')}</span>
            </NavLink>
          </div>
        </nav>
        <div
          className={'connection ' + (online ? '' : 'down')}
          aria-label={t(online ? 'online' : 'offline')}
          title={t(online ? 'online' : 'offline')}
        >
          <i />
          <span>{t(online ? 'online' : 'offline')}</span>
        </div>
      </aside>
      <main>
        <Suspense fallback={<Loading />}>
          <Routes>
            <Route path="/" element={<Home />} />
            <Route path="/libraries" element={<Libraries />} />
            <Route path="/tags" element={<Tags />} />
            <Route path="/markers" element={<MarkerBrowser />} />
            <Route path="/duplicates" element={<Duplicates />} />
            <Route path="/tasks" element={<Tasks />} />
            <Route path="/settings" element={<Settings />} />
            <Route path="/videos/:id" element={<Detail />} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </Suspense>
      </main>
    </div>
  )
}
createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={cache}>
    <BrowserRouter>
      <App />
    </BrowserRouter>
  </QueryClientProvider>,
)
