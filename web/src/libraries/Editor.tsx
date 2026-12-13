import { useId, useState } from 'react'
import { Link } from 'react-router-dom'
import { useQueries } from '@tanstack/react-query'
import { Tabs } from 'radix-ui'
import {
  AlertCircle,
  ArrowRightLeft,
  Folder,
  FolderOpen,
  FolderPlus,
  HardDrive,
  ScanLine,
  Settings2,
  Trash2,
} from 'lucide-react'
import {
  api,
  cache,
  defaultThumbnailSettings,
  thumbnailModes,
  useWrite,
  type Library,
  type Root,
  type ThumbnailMode,
} from '../api'
import { useI18n } from '../i18n'
import { useThumbnailSettings } from '../ThumbnailFields'
import { scanBody } from '../filters'
import { Actions, Button, Input, Modal, Problem, Select, Switch } from '../ui'
import { ConfirmScan, ScanInfo } from '../roots'
import { Cover, CoverUpload } from './Cover'
import { FolderPicker, IncludeSubfolders } from './FolderPicker'
import { SettingsSection } from './SettingsSection'
import { useTitleRules } from './TitleRules'
import {
  fromRoot,
  folderPayload,
  localFilePrefix,
  newFolder,
  parseIgnorePatterns,
  type FolderDraft,
  type Location,
} from './folders'

export type Detail = Library & { folders: Root[] }

function FolderStatus({ root }: { root: Root }) {
  const { t, date } = useI18n()
  return (
    <div className="lib-folder-status">
      <div className="row flex-wrap muted small">
        <span className={root.available ? 'lib-available' : 'warning'}>
          {t(root.available ? 'available' : 'unavailable')}
        </span>
        <span>{t('total', { count: root.video_count })}</span>
        <span className={root.missing ? 'warning' : ''}>{t('lib.missing', { count: root.missing })}</span>
        <span>{root.last_scanned_at ? t('lastScan', { date: date(root.last_scanned_at) }) : t('never')}</span>
      </div>
      {!root.available && <p className="warning">{t('lib.limited')}</p>}
      {root.scan && (
        <>
          <div className="row flex-wrap small">
            <Link className="accent" to={'/tasks?tab=queue&scan_run_id=' + root.scan.id}>
              {t('lib.folderScan', { id: root.scan.id })} · {t(root.scan.status)}
            </Link>
            <ScanInfo scan={root.scan} />
          </div>
          {root.scan.status === 'awaiting_confirmation' && <ConfirmScan scan={root.scan} />}
        </>
      )}
    </div>
  )
}

function FolderActions({
  root,
  disableMove,
  disableScan,
  remove,
  move,
}: {
  root?: Root
  disableMove: boolean
  disableScan: boolean
  remove: () => void
  move: () => void
}) {
  const { t } = useI18n()
  const scan = useWrite()
  return (
    <>
      <div className="row flex-wrap lib-folder-actions">
        {root && (
          <>
            <Link className="btn small" to={'/?root=' + root.id}>
              <FolderOpen />
              {t('view')}
            </Link>
            <Button
              className="small"
              disabled={!root.enabled || !root.available || scan.isPending || disableScan}
              onClick={() => scan.mutate({ path: '/scan-runs', data: scanBody({ root: root.id }) })}
            >
              <ScanLine />
              {t('lib.scanFolder')}
            </Button>
            <Button
              className="small"
              disabled={disableMove}
              title={disableMove ? t('lib.moveSave') : undefined}
              onClick={move}
            >
              <ArrowRightLeft />
              {t('lib.move')}
            </Button>
          </>
        )}
        <Button className="small ml-auto" variant="ghost" onClick={remove}>
          <Trash2 />
          {t('lib.removeFolder')}
        </Button>
      </div>
      <Problem error={scan.error} />
    </>
  )
}

function MoveFolder({
  library,
  root,
  targets,
  close,
  done,
}: {
  library: Library
  root: FolderDraft
  targets: Library[]
  close: () => void
  done: () => void
}) {
  const { t } = useI18n()
  const [destination, select] = useState(String(targets[0]?.id ?? ''))
  const move = useWrite(done)
  const valid = targets.some((item) => String(item.id) === destination)
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        if (valid)
          move.mutate({
            path: '/roots/' + root.id + '/move',
            data: { library_id: Number(destination), from_library_id: library.id },
          })
      }}
    >
      <p>{t('lib.moveHint', { name: root.name })}</p>
      <div className="notice">
        <Folder />
        {root.path}
      </div>
      {targets.length ? (
        <div className="setting">
          <span>{t('lib.destination')}</span>
          <Select
            label={t('lib.destination')}
            className="lib-destination"
            value={destination}
            onChange={select}
            items={targets.map((target) => ({
              value: String(target.id),
              label:
                targets.filter((other) => other.name === target.name).length > 1
                  ? target.name + ' · #' + target.id
                  : target.name,
            }))}
          />
        </div>
      ) : (
        <p>{t('lib.noDestination')}</p>
      )}
      <Actions
        save={t('lib.moveAction')}
        disabled={move.isPending || !valid}
        close={close}
        error={move.error}
      />
    </form>
  )
}

type Props = {
  detail?: Detail
  roots: Root[]
  libraries: Library[]
  close: () => void
}

export default function Editor({ detail, roots, libraries, close }: Props) {
  const { t } = useI18n()
  const [revision, setRevision] = useState(detail?.updated_at)
  const [name, rename] = useState(detail?.name ?? '')
  const [cover, setCover] = useState<string>()
  const [reading, setReading] = useState(false)
  const [thumbnailMode, setThumbnailMode] = useState<ThumbnailMode>(detail?.thumbnail_mode ?? 'manual')
  const thumbnails = useThumbnailSettings(detail?.thumbnail_settings ?? defaultThumbnailSettings)
  const [thumbnailsOpen, setThumbnailsOpen] = useState(true)
  const titles = useTitleRules(detail?.title_rules ?? [], detail?.tag_extraction)
  const [ignoreOpen, setIgnoreOpen] = useState(true)
  const ignoreId = useId()
  const prefixId = useId()
  const savedPatterns = detail?.ignore_patterns.join('\n') ?? ''
  const [ignoreText, setIgnoreText] = useState(savedPatterns)
  const ignorePatterns = parseIgnorePatterns(ignoreText)
  const ignoreChanged = !!detail && ignorePatterns.join('\n') !== savedPatterns
  const scanSettingsChanged =
    !!detail &&
    (ignoreChanged ||
      titles.changed ||
      thumbnailMode !== detail.thumbnail_mode ||
      (thumbnailMode === 'auto' &&
        (!thumbnails.valid ||
          JSON.stringify(thumbnails.settings) !== JSON.stringify(detail.thumbnail_settings))))
  const [folders, setFolders] = useState<FolderDraft[]>(() => detail?.folders.map(fromRoot) ?? [])
  const [picker, showPicker] = useState(false)
  const [action, setAction] = useState<{ kind: 'remove' | 'move'; folder: FolderDraft; open: boolean }>()
  const save = useWrite(close)
  const invalidPattern = save.error?.message === 'invalid_ignore_pattern'
  const busy = reading || save.isPending
  const stale = revision !== detail?.updated_at
  const coverUrl = cover ?? detail?.cover_url

  const previews = useQueries({
    queries: folders.map((folder) => {
      const prefix = folder.prefix.trim()
      return {
        queryKey: ['prefix', folder.path, prefix],
        queryFn: async ({ signal }: { signal: AbortSignal }) => {
          await new Promise((resolve) => setTimeout(resolve, 200))
          signal.throwIfAborted()
          if (/^[^/]+:\/\/[^/]*@/.test(prefix)) throw new Error('invalid_prefix')
          return api<{ url: string }>('/roots/preview', 'POST', { prefix }, signal)
        },
        enabled: !!prefix,
        retry: false,
        gcTime: 0,
      }
    }),
  })
  const sourceError = folders.some((folder, index) => !folder.name.trim() || previews[index].isError)
  const settingsError = !thumbnails.valid || titles.hasError || invalidPattern
  const valid =
    thumbnails.valid &&
    titles.valid &&
    name.trim() &&
    folders.every((item, index) => item.name.trim() && (!item.prefix.trim() || previews[index].isSuccess))

  function add(location: Location) {
    setFolders((current) => [...current, newFolder(location)])
    showPicker(false)
  }

  function update(index: number, change: Partial<FolderDraft>) {
    setFolders((current) => current.map((item, i) => (i === index ? { ...item, ...change } : item)))
  }
  function dismiss() {
    setAction((current) => current && { ...current, open: false })
  }
  function remove(folder: FolderDraft) {
    setFolders((current) => current.filter((item) => item.path !== folder.path))
    dismiss()
  }
  function moved(folder: FolderDraft) {
    // Move is an independent transaction. Keep every other local edit and use
    // the revision fetched by useWrite after that transaction.
    const fresh = cache.getQueryData<Detail>(['server', '/libraries/' + detail?.id])
    if (fresh && !fresh.folders.some((item) => item.id === folder.id)) setRevision(fresh.updated_at)
    remove(folder)
  }

  return (
    <>
      <form
        className="lib-editor"
        noValidate
        onSubmit={(event) => {
          if (event.target !== event.currentTarget) return
          event.preventDefault()
          if (!valid || busy || stale) return
          save.mutate({
            path: detail ? '/libraries/' + detail.id : '/libraries',
            method: detail ? 'PATCH' : 'POST',
            data: {
              name: name.trim(),
              revision,
              cover,
              thumbnail_mode: thumbnailMode,
              thumbnail_settings: thumbnails.settings,
              title_rules: titles.rules,
              tag_extraction: titles.extraction,
              ignore_patterns: ignorePatterns,
              folders: folders.map(folderPayload),
            },
          })
        }}
      >
        <Tabs.Root defaultValue="sources" asChild>
          <fieldset className="lib-editor-panels" disabled={busy}>
            <div className="lib-identity">
              <Cover url={coverUrl} id={detail?.id} />
              <div className="min-w-0">
                <label>
                  {t('lib.name')}
                  <Input autoComplete="off" value={name} onChange={(event) => rename(event.target.value)} />
                </label>
                <CoverUpload url={coverUrl} onChange={setCover} onReading={setReading} />
              </div>
            </div>
            <Tabs.List className="lib-editor-tabs" aria-label={t(detail ? 'lib.edit' : 'lib.add')}>
              <Tabs.Trigger className="row" value="sources" aria-invalid={sourceError}>
                {sourceError ? <AlertCircle className="warning" /> : <Folder />}
                {t('lib.sources')}
              </Tabs.Trigger>
              <Tabs.Trigger className="row" value="settings" aria-invalid={settingsError}>
                {settingsError ? <AlertCircle className="warning" /> : <Settings2 />}
                {t('settings')}
              </Tabs.Trigger>
            </Tabs.List>
            <Tabs.Content value="sources" className="dialog-body">
              <div className="row lib-folders-title">
                <h3>{t('lib.folders')}</h3>
                <span className="count">{folders.length}</span>
                <Button className="small ml-auto" onClick={() => showPicker(true)}>
                  <FolderPlus />
                  {t('lib.addFolder')}
                </Button>
              </div>
              {!folders.length && (
                <div className="lib-no-folders">
                  <FolderOpen />
                  <p>{t('lib.emptyFolders')}</p>
                </div>
              )}
              {!!folders.length && <p className="lib-prefix-hint">{t('lib.prefixHint')}</p>}
              {folders.map((folder, index) => {
                const root = folder.id
                  ? (roots.find((item) => item.id === folder.id) ??
                    detail?.folders.find((item) => item.id === folder.id))
                  : undefined
                const changed =
                  !!root &&
                  (root.enabled !== folder.enabled ||
                    root.name !== folder.name ||
                    (root.external_playback_prefix ?? '') !== folder.prefix)
                const scopeChanged = !!root && root.include_subfolders !== folder.include_subfolders
                const preview = previews[index]
                const localPrefix = localFilePrefix(folder.path)
                return (
                  <section key={folder.path} className="lib-folder" aria-label={folder.name || folder.path}>
                    <div className="row">
                      <Folder size={18} className="accent" />
                      <Input
                        className="lib-folder-name"
                        aria-label={t('lib.folderName')}
                        aria-invalid={!folder.name.trim()}
                        value={folder.name}
                        onChange={(event) => update(index, { name: event.target.value })}
                      />
                      <span className="muted small">{t(folder.enabled ? 'on' : 'off')}</span>
                      <Switch
                        label={t('lib.switch', { name: folder.name || folder.path })}
                        checked={folder.enabled}
                        disabled={!!root && !root.available && !folder.enabled}
                        onChange={(enabled) => update(index, { enabled })}
                      />
                    </div>
                    <div className="lib-path">{folder.path}</div>
                    {root && <FolderStatus root={root} />}
                    <IncludeSubfolders
                      checked={folder.include_subfolders}
                      onChange={(include_subfolders) => update(index, { include_subfolders })}
                    />
                    <div className="row flex-wrap justify-between lib-prefix-heading">
                      <label htmlFor={prefixId + index}>{t('prefix')}</label>
                      {localPrefix && (
                        <Button
                          variant="ghost"
                          className="small"
                          title={localPrefix}
                          disabled={folder.prefix === localPrefix}
                          onClick={() => update(index, { prefix: localPrefix })}
                        >
                          <HardDrive />
                          {t('lib.useLocalPath')}
                        </Button>
                      )}
                    </div>
                    <Input
                      id={prefixId + index}
                      value={folder.prefix}
                      placeholder={localPrefix ? 'file:///D:/Videos' : t('example')}
                      autoComplete="off"
                      autoCapitalize="off"
                      spellCheck={false}
                      aria-invalid={preview.isError}
                      onChange={(event) => update(index, { prefix: event.target.value })}
                    />
                    {preview.error ? (
                      <Problem error={preview.error} />
                    ) : (
                      <div className="lib-preview muted small">
                        {t('lib.preview')} ·{' '}
                        {folder.prefix.trim()
                          ? (preview.data?.url ?? t('loading'))
                          : window.location.origin + '/api/videos/42/file'}
                      </div>
                    )}
                    <FolderActions
                      root={root}
                      disableMove={changed || scopeChanged || stale}
                      disableScan={scanSettingsChanged || scopeChanged || stale}
                      move={() => setAction({ folder, kind: 'move', open: true })}
                      remove={() =>
                        folder.id ? setAction({ folder, kind: 'remove', open: true }) : remove(folder)
                      }
                    />
                    {(changed || scopeChanged) && (
                      <p className="small">{t(scopeChanged ? 'lib.scopeSave' : 'lib.moveSave')}</p>
                    )}
                  </section>
                )
              })}
            </Tabs.Content>
            <Tabs.Content value="settings" className="dialog-body">
              <SettingsSection
                label={t('thumbnail')}
                badge={[
                  t('lib.thumbnailMode.' + thumbnailMode),
                  `${thumbnails.settings.rows}×${thumbnails.settings.cols} · ${t('format.' + thumbnails.settings.format)}`,
                ]}
                open={thumbnailsOpen}
                onChange={setThumbnailsOpen}
                error={thumbnails.error}
              >
                <div className="setting">
                  <span>{t('lib.thumbnailMode')}</span>
                  <Select
                    label={t('lib.thumbnailMode')}
                    value={thumbnailMode}
                    items={thumbnailModes.map((value) => ({ value, label: t('lib.thumbnailMode.' + value) }))}
                    onChange={(value) => setThumbnailMode(value as ThumbnailMode)}
                  />
                </div>
                <p className="small">{t('lib.thumbnailModeHint.' + thumbnailMode)}</p>
                {thumbnails.fields}
              </SettingsSection>
              {titles.fields}
              <SettingsSection
                label={t('lib.ignorePatterns')}
                badge={ignorePatterns.length}
                open={ignoreOpen}
                onChange={setIgnoreOpen}
              >
                <textarea
                  aria-label={t('lib.ignorePatterns')}
                  className="field input"
                  rows={3}
                  placeholder={'*.tmp.mp4\n**/Extras/'}
                  spellCheck={false}
                  autoCapitalize="off"
                  autoCorrect="off"
                  aria-describedby={ignoreId + '-hint'}
                  aria-invalid={invalidPattern}
                  value={ignoreText}
                  onChange={(event) => {
                    if (invalidPattern) save.reset()
                    setIgnoreText(event.target.value)
                  }}
                />
                <p id={ignoreId + '-hint'}>{t('lib.ignoreHint')}</p>
              </SettingsSection>
            </Tabs.Content>
          </fieldset>
        </Tabs.Root>
        <div className="editor-footer">
          {stale ? (
            <Problem error={new Error('conflict')} />
          ) : (
            <p>
              {t(
                ignoreChanged
                  ? 'lib.ignoreSave'
                  : scanSettingsChanged
                    ? 'lib.scanSettingsSave'
                    : 'lib.notScanned',
              )}
            </p>
          )}
          <Actions close={close} save={t('save')} disabled={busy || stale || !valid} error={save.error} />
        </div>
      </form>
      <Modal open={picker} title={t('lib.addFolder')} onClose={() => showPicker(false)}>
        <FolderPicker
          add={add}
          close={() => showPicker(false)}
          paths={[
            ...roots.filter((root) => root.library_id !== detail?.id).map((root) => root.mount_path),
            ...folders.map((item) => item.path),
          ]}
          pendingRemovals={(detail?.folders ?? [])
            .filter((root) => !folders.some((folder) => folder.id === root.id))
            .map((root) => root.mount_path)}
        />
      </Modal>
      <Modal
        open={!!action?.open}
        title={t(action?.kind === 'move' ? 'lib.move' : 'lib.removeFolder')}
        onClose={dismiss}
      >
        {action &&
          (action.kind === 'move' && detail ? (
            <MoveFolder
              key={action.folder.path}
              library={detail}
              root={action.folder}
              targets={libraries.filter((item) => item.id !== detail.id)}
              close={dismiss}
              done={() => moved(action.folder)}
            />
          ) : (
            <form
              onSubmit={(event) => {
                event.preventDefault()
                remove(action.folder)
              }}
            >
              <p>{t('lib.removeHint')}</p>
              <div className="notice">
                <Folder />
                {action.folder.path}
              </div>
              <Actions danger close={dismiss} save={t('lib.removeFolder')} />
            </form>
          ))}
      </Modal>
    </>
  )
}
