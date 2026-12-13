import { useState } from 'react'
import { ArrowUp, ChevronRight, Folder, FolderOpen, HardDrive, Plus } from 'lucide-react'
import { joinPath, useData, useMounts, type Mount } from '../api'
import { useI18n } from '../i18n'
import { Button, Loading, Problem, Switch } from '../ui'

import { overlap, type Location } from './folders'

export function IncludeSubfolders({
  checked,
  onChange,
}: {
  checked: boolean
  onChange: (value: boolean) => void
}) {
  const { t } = useI18n()
  const label = t('lib.includeSubfolders')
  return (
    <label className="lib-subfolders">
      {label}
      <Switch label={label} checked={checked} onChange={onChange} />
    </label>
  )
}

export function FolderPicker({
  paths,
  pendingRemovals,
  add,
  close,
}: {
  paths: string[]
  pendingRemovals: string[]
  add: (location: Location) => void
  close: () => void
}) {
  const { t } = useI18n()
  const mounts = useMounts()
  const [mountId, select] = useState<number | null>(null)
  const [dir, setDir] = useState('')
  const [includeSubfolders, setIncludeSubfolders] = useState(true)
  const mount = mounts.data?.find((item) => item.id === mountId)
  const children = useData<{ directories: string[] }>(
    '/mounts/' + mountId + '/browse?dir=' + encodeURIComponent(dir),
    !!mount?.available,
  )
  const current = mount ? (dir ? joinPath(mount.path, dir) : mount.path) : ''
  const conflict = current && overlap(current, [...paths, ...pendingRemovals])
  const unavailable = mountId != null && mounts.data && !mount?.available
  function change(next: string) {
    setDir(next)
    setIncludeSubfolders(true)
  }
  function enter(item: Mount) {
    select(item.id)
    change('')
  }
  function up() {
    if (!dir) select(null)
    else change(dir.split('/').slice(0, -1).join('/'))
  }
  const directories = children.data?.directories ?? []
  const canAdd = mount?.available && children.isSuccess && !children.isFetching && !conflict
  return (
    <div className="lib-picker">
      {mountId == null ? (
        <>
          <p>{t('lib.browseHint')}</p>
          <h3 className="mt-4">{t('lib.mounts')}</h3>
          <Problem error={mounts.error} retry={mounts.refetch} />
          {mounts.isLoading && <Loading />}
          {!!mounts.data && (
            <div className="lib-directory-list">
              {mounts.data.map((item) => (
                <Button key={item.id} variant="ghost" disabled={!item.available} onClick={() => enter(item)}>
                  <HardDrive />
                  <span>{item.path}</span>
                  {item.available ? <ChevronRight /> : <span className="warning">{t('unavailable')}</span>}
                </Button>
              ))}
              {!mounts.data.length && (
                <div className="blank">
                  <HardDrive />
                  {t('lib.noMounts')}
                </div>
              )}
            </div>
          )}
          <p>{t('lib.mountHint')}</p>
        </>
      ) : (
        <>
          <div className="row">
            <Button className="icon" aria-label={t('lib.parent')} title={t('lib.parent')} onClick={up}>
              <ArrowUp />
            </Button>
            <strong className="break-all">{current || t('lib.mounts')}</strong>
          </div>
          {unavailable ? (
            <div className="notice warning">{t('lib.limited')}</div>
          ) : (
            <div className="lib-directory-list" key={current}>
              {children.isLoading && <Loading />}
              <Problem error={children.error} retry={children.refetch} />
              {directories.map((name) => (
                <Button key={name} variant="ghost" onClick={() => change(dir ? dir + '/' + name : name)}>
                  <Folder />
                  <span>{name}</span>
                  <ChevronRight />
                </Button>
              ))}
              {!directories.length && children.isSuccess && (
                <div className="blank">
                  <FolderOpen />
                  {t('lib.noChildren')}
                </div>
              )}
            </div>
          )}
          {conflict && (
            <p className="warning" role="status">
              {t(pendingRemovals.includes(conflict) ? 'lib.pendingRemoval' : 'lib.overlap', {
                path: conflict,
              })}
            </p>
          )}
          {!unavailable && !conflict && children.isSuccess && (
            <IncludeSubfolders checked={includeSubfolders} onChange={setIncludeSubfolders} />
          )}
        </>
      )}
      <div className="row justify-end mt-5">
        <Button onClick={close}>{t('cancel')}</Button>
        {mount && (
          <Button
            variant="primary"
            disabled={!canAdd}
            onClick={() =>
              add({
                mount_id: mount.id,
                relative_path: dir,
                include_subfolders: includeSubfolders,
                path: current,
              })
            }
          >
            <Plus />
            {t('lib.select')}
          </Button>
        )}
      </div>
    </div>
  )
}
