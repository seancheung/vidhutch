import { useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import {
  Ellipsis,
  FileX2,
  Folder,
  Images,
  ImageMinus,
  Link2,
  Pencil,
  Plus,
  ScanLine,
  Tags,
  TextCursorInput,
  Trash2,
  TriangleAlert,
  X,
} from 'lucide-react'
import {
  type Library,
  type Root,
  tagExtractionConfigured,
  useData,
  useLibraries,
  useRoots,
  useWrite,
} from './api'
import { useI18n } from './i18n'
import { scanBody } from './filters'
import { MissingFiles } from './roots'
import { Actions, Button, Loading, Menu, MenuAction, Modal, Problem, Switch } from './ui'
import { Cover } from './libraries/Cover'
import { BulkRelink } from './libraries/BulkRelink'
import { DeleteMissing } from './libraries/DeleteMissing'
import Editor, { type Detail } from './libraries/Editor'
import './libraries/libraries.css'

type Extraction = 'extractTitles' | 'extractTags'
type DialogState =
  | { mode: 'add' }
  | { mode: 'edit'; id: number }
  | { mode: 'clearThumbnails'; library: Library }
  | { mode: 'clearMissing'; library: Library; count: number }
  | { mode: 'bulkRelink'; library: Library }
  | { mode: Extraction; library: Library }
  | { mode: 'delete'; detail: Detail }

function useLibraryJobs(folders: Root[], scope: Library | Library[]) {
  const { t } = useI18n()
  const go = useNavigate()
  const { mutate, isPending, data: result, error, reset } = useWrite<{ ids: number[] }>()
  const nothingQueued = result?.ids.length === 0
  useEffect(() => {
    if (!nothingQueued) return
    const timer = window.setTimeout(reset, 4000)
    return () => window.clearTimeout(timer)
  }, [nothingQueued, reset])
  const eligible = folders.filter((folder) => folder.available && folder.enabled)
  const library = Array.isArray(scope) ? undefined : scope
  const generationAllowed = new Set(
    (Array.isArray(scope) ? scope : [scope])
      .filter((item) => item.thumbnail_mode !== 'disabled')
      .map((item) => item.id),
  )
  function submit(path: string, destination: string, data?: object) {
    mutate(
      { path, data },
      {
        onSuccess: ({ ids }) => {
          if (ids.length) go(destination)
        },
      },
    )
  }
  return {
    canScan: !isPending && eligible.length > 0,
    canGenerate:
      !isPending &&
      eligible.some((folder) => folder.video_count > 0 && generationAllowed.has(folder.library_id)),
    scan: () => submit('/scan-runs', '/tasks?tab=scans', scanBody({ library: library?.id })),
    generate: () =>
      submit(
        library ? '/libraries/' + library.id + '/thumbnails' : '/thumbnails/generate',
        '/tasks?tab=queue&type=thumbnail',
      ),
    feedback: (
      <>
        <Problem error={error} />
        {nothingQueued && (
          <div className="notice" role="status">
            {t('lib.noThumbnailsNeeded')}
          </div>
        )}
      </>
    ),
  }
}

function LibraryCard({
  library,
  folders,
  open,
}: {
  library: Library
  folders: Root[]
  open: (dialog: DialogState) => void
}) {
  const { t } = useI18n()
  const jobs = useLibraryJobs(folders, library)
  const missing = folders.reduce((sum, folder) => sum + folder.missing, 0)
  const awaiting = folders.some((folder) => folder.scan?.status === 'awaiting_confirmation')
  const unavailable = folders.some((folder) => !folder.available)
  const running = folders.some((folder) => ['queued', 'running'].includes(folder.scan?.status ?? ''))
  const status = awaiting ? 'lib.confirmPending' : unavailable ? 'unavailable' : running ? 'scanning' : null
  return (
    <article className="lib-card">
      <Link to={'/?library=' + library.id} className="lib-card-link">
        <Cover url={library.cover_url} id={library.id} />
        <div className="lib-caption">
          <h2 title={library.name}>{library.name}</h2>
          <p>
            {t('lib.folderCount', { count: library.folder_count })} ·{' '}
            {t('total', { count: library.video_count })}
          </p>
        </div>
      </Link>
      {status && (
        <Button
          variant="bare"
          className="lib-scan-state"
          onClick={() => open({ mode: 'edit', id: library.id })}
        >
          {running && !awaiting && !unavailable ? <ScanLine /> : <TriangleAlert />}
          {t(status)}
        </Button>
      )}
      <Menu
        trigger={
          <Button
            className="icon lib-menu"
            variant="ghost"
            aria-label={t('lib.menu', { name: library.name })}
          >
            <Ellipsis />
          </Button>
        }
      >
        <MenuAction onSelect={() => open({ mode: 'edit', id: library.id })}>
          <Pencil />
          {t('edit')}
        </MenuAction>
        <MenuAction disabled={!jobs.canScan} onSelect={jobs.scan}>
          <ScanLine />
          {t('scan')}
        </MenuAction>
        <MenuAction disabled={!jobs.canGenerate} onSelect={jobs.generate}>
          <Images />
          {t('lib.generate')}
        </MenuAction>
        <MenuAction
          disabled={!library.video_count}
          onSelect={() => open({ mode: 'clearThumbnails', library })}
        >
          <ImageMinus />
          {t('lib.clearThumbnails')}
        </MenuAction>
        <MenuAction disabled={!library.video_count} onSelect={() => open({ mode: 'extractTitles', library })}>
          <TextCursorInput />
          {t('extractTitles')}
        </MenuAction>
        <MenuAction
          disabled={!library.video_count || !tagExtractionConfigured(library.tag_extraction)}
          onSelect={() => open({ mode: 'extractTags', library })}
        >
          <Tags />
          {t('extractTags')}
        </MenuAction>
        <MenuAction disabled={!missing} onSelect={() => open({ mode: 'bulkRelink', library })}>
          <Link2 />
          {t('lib.bulkRelink')}
        </MenuAction>
        <MenuAction
          disabled={!missing || folders.length !== library.folder_count}
          onSelect={() => open({ mode: 'clearMissing', library, count: missing })}
        >
          <FileX2 />
          {t('lib.clearMissing')}
        </MenuAction>
        <MenuAction
          disabled={folders.length !== library.folder_count}
          onSelect={() => open({ mode: 'delete', detail: { ...library, folders } })}
        >
          <Trash2 className="warning" />
          <span className="warning">{t('delete')}</span>
        </MenuAction>
      </Menu>
      {jobs.feedback}
    </article>
  )
}

function ExtractLibrary({
  mode,
  library,
  close,
  queued,
}: {
  mode: Extraction
  library: Library
  close: () => void
  queued: (id: number) => void
}) {
  const { t } = useI18n()
  const [includeEdited, setIncludeEdited] = useState(false)
  const titles = mode === 'extractTitles'
  const submit = useWrite<{ id: number }>(({ id }) => {
    queued(id)
    close()
  })
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        if (submit.isPending) return
        submit.mutate({
          path: '/libraries/' + library.id + (titles ? '/titles/extract' : '/tags/extract'),
          data: titles ? { include_edited: includeEdited } : {},
        })
      }}
    >
      <p>{t(titles ? 'extractTitlesHint' : 'extractLibraryTagsHint', { name: library.name })}</p>
      {titles && (
        <div className="setting">
          <span>{t('includeEditedTitles')}</span>
          <Switch
            label={t('includeEditedTitles')}
            checked={includeEdited}
            onChange={setIncludeEdited}
            disabled={submit.isPending}
          />
        </div>
      )}
      {includeEdited && <p className="warning">{t('overwriteEditedTitles')}</p>}
      <p>{t('extractionCancelHint')}</p>
      <Actions
        save={t(mode)}
        close={close}
        danger={includeEdited}
        disabled={submit.isPending}
        error={submit.error}
      />
    </form>
  )
}

function ClearThumbnails({ library, close }: { library: Library; close: () => void }) {
  const { t } = useI18n()
  const clear = useWrite(close)
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        clear.mutate({ path: '/libraries/' + library.id + '/thumbnails', method: 'DELETE' })
      }}
    >
      <p>{t('lib.clearThumbnailsHint', { name: library.name })}</p>
      <Actions
        save={t('lib.clearThumbnails')}
        danger
        close={close}
        disabled={clear.isPending}
        error={clear.error}
      />
    </form>
  )
}

function DeleteLibrary({ detail, close }: { detail: Detail; close: () => void }) {
  const { t } = useI18n()
  const remove = useWrite(close)
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        remove.mutate({
          path: '/libraries/' + detail.id,
          method: 'DELETE',
          data: { revision: detail.updated_at },
        })
      }}
    >
      <p>{t(detail.folders.length ? 'lib.deleteHint' : 'lib.deleteEmpty', { name: detail.name })}</p>
      {!!detail.folders.length && (
        <ul className="lib-delete-list">
          {detail.folders.map((folder) => (
            <li key={folder.id} className="row">
              <Folder />
              <div>
                <strong>{folder.name}</strong>
                <p>{folder.mount_path}</p>
              </div>
            </li>
          ))}
        </ul>
      )}
      <Actions save={t('lib.delete')} danger close={close} disabled={remove.isPending} error={remove.error} />
    </form>
  )
}

function LibraryDialog({
  id,
  libraries,
  roots,
  close,
}: {
  id?: number
  libraries: Library[]
  roots: Root[]
  close: () => void
}) {
  const detail = useData<Detail>('/libraries/' + id, id != null)
  if (id != null && !detail.data) {
    return (
      <div className="dialog-body">
        {detail.error ? <Problem error={detail.error} retry={detail.refetch} /> : <Loading />}
      </div>
    )
  }
  return <Editor detail={detail.data} roots={roots} libraries={libraries} close={close} />
}

export default function Libraries() {
  const { t } = useI18n()
  const libraries = useLibraries()
  const roots = useRoots()
  const [queued, setQueued] = useState<{ id: number; name: string; mode: Extraction }>()
  const [dialog, setDialog] = useState<DialogState & { open: boolean }>({
    mode: 'add',
    open: false,
  })
  const open = (state: DialogState) => setDialog({ ...state, open: true })
  const close = () => setDialog((current) => ({ ...current, open: false }))
  const folders = roots.data ?? []
  const cards = libraries.data ?? []
  const jobs = useLibraryJobs(folders, cards)

  return (
    <section className="page lib-page">
      <header className="heading">
        <h1>{t('libraries')}</h1>
        <div className="row ml-auto flex-wrap lib-actions">
          <Button disabled={!jobs.canScan} onClick={jobs.scan}>
            <ScanLine />
            {t('lib.scanAll')}
          </Button>
          <Button disabled={!jobs.canGenerate} onClick={jobs.generate} title={t('lib.generateHint')}>
            <Images />
            {t('lib.generate')}
          </Button>
          <Button variant="primary" onClick={() => open({ mode: 'add' })}>
            <Plus />
            {t('lib.add')}
          </Button>
        </div>
      </header>
      {jobs.feedback}
      {queued && (
        <div role="status" className="notice">
          <span>{t('extractionQueued', { name: queued.name, action: t(queued.mode) })}</span>
          <Link className="accent shrink-0" to={'/tasks?tab=queue&id=' + queued.id}>
            {t('viewJob', { id: queued.id })}
          </Link>
          <Button
            variant="ghost"
            className="icon small ml-auto"
            aria-label={t('close')}
            onClick={() => setQueued(undefined)}
          >
            <X />
          </Button>
        </div>
      )}
      <Problem
        error={libraries.error || roots.error}
        retry={() => {
          void libraries.refetch()
          void roots.refetch()
        }}
      />
      {libraries.isLoading ? (
        <Loading />
      ) : cards.length ? (
        <div className="lib-cards">
          {cards.map((library) => (
            <LibraryCard
              key={library.id}
              library={library}
              open={open}
              folders={folders.filter((folder) => folder.library_id === library.id)}
            />
          ))}
        </div>
      ) : (
        !libraries.error && (
          <div className="lib-empty">
            <Cover />
            <h2>{t('lib.empty')}</h2>
            <p>{t('lib.emptyText')}</p>
          </div>
        )
      )}
      <MissingFiles />
      <Modal
        open={dialog.open}
        title={t(
          dialog.mode === 'extractTitles' || dialog.mode === 'extractTags'
            ? dialog.mode
            : 'lib.' + dialog.mode,
        )}
        wide={dialog.mode === 'add' || dialog.mode === 'edit' || dialog.mode === 'bulkRelink'}
        editor={dialog.mode === 'add' || dialog.mode === 'edit'}
        onClose={close}
      >
        {dialog.mode === 'delete' ? (
          <DeleteLibrary detail={dialog.detail} close={close} />
        ) : dialog.mode === 'bulkRelink' ? (
          <BulkRelink library={dialog.library} close={close} />
        ) : dialog.mode === 'clearMissing' ? (
          <DeleteMissing target={dialog} close={close} />
        ) : dialog.mode === 'clearThumbnails' ? (
          <ClearThumbnails library={dialog.library} close={close} />
        ) : dialog.mode === 'extractTitles' || dialog.mode === 'extractTags' ? (
          <ExtractLibrary
            key={dialog.mode + dialog.library.id}
            library={dialog.library}
            mode={dialog.mode}
            close={close}
            queued={(id) => setQueued({ id, name: dialog.library.name, mode: dialog.mode })}
          />
        ) : (
          <LibraryDialog
            key={dialog.mode === 'edit' ? dialog.id : 'add'}
            id={dialog.mode === 'edit' ? dialog.id : undefined}
            roots={folders}
            libraries={cards}
            close={close}
          />
        )}
      </Modal>
    </section>
  )
}
