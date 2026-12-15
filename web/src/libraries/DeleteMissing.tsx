import { useId, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api, pathOf, useWrite, type Item, type Library } from '../api'
import { useI18n } from '../i18n'
import { Actions, Loading, Modal, Problem } from '../ui'

type Target = { video: Item } | { library: Library; count: number }
type Snapshot = { revision: number; count: number; token: string }

export function DeleteMissing({
  target,
  close,
  onDeleted,
}: {
  target: Target
  close: () => void
  onDeleted?: () => void
}) {
  const { t } = useI18n()
  const remove = useWrite()
  const path =
    'video' in target ? '/videos/' + target.video.id : '/libraries/' + target.library.id + '/missing'
  // Freeze one selection per dialog. SSE updates must not change what Delete confirms.
  const dialogId = useId()
  const preview = useQuery({
    queryKey: ['missing-preview', path, dialogId],
    queryFn: ({ signal }) => api<Snapshot>(path, 'GET', undefined, signal),
    enabled: 'library' in target,
    staleTime: Infinity,
    gcTime: 0,
  })
  if ('library' in target) {
    if (preview.error) return <Problem error={preview.error} retry={preview.refetch} />
    if (!preview.data) return <Loading />
    if (preview.data.revision !== target.library.updated_at || preview.data.count !== target.count)
      return <Problem error={new Error('conflict')} />
  }
  const data =
    'video' in target
      ? { revision: target.video.updated_at, version: target.video.source_version }
      : preview.data
  const disabled = remove.isPending || remove.error?.message === 'conflict'
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        if (disabled) return
        remove.mutate({ path, data, method: 'DELETE' }, { onSuccess: onDeleted ?? close })
      }}
    >
      {'video' in target ? (
        <>
          <div>{t('lib.deleteMissingHint', { name: target.video.title })}</div>
          <p>{pathOf(target.video)}</p>
        </>
      ) : (
        <div>{t('lib.clearMissingHint', { name: target.library.name, count: target.count })}</div>
      )}
      <p className="mt-3">{t('lib.missingRemoval')}</p>
      <Actions
        save={t('video' in target ? 'delete' : 'lib.clearMissing')}
        danger
        close={close}
        disabled={disabled}
        error={remove.error}
      />
    </form>
  )
}

export function useDeleteMissing<T extends Item = Item>(onDeleted?: () => void) {
  const { t } = useI18n()
  const [video, select] = useState<T>()
  const close = () => select(undefined)
  return {
    request: select,
    video,
    dialog: (
      <Modal title={t('lib.deleteMissing')} open={!!video} onClose={close}>
        {video && <DeleteMissing target={{ video }} close={close} onDeleted={onDeleted} />}
      </Modal>
    ),
  }
}
