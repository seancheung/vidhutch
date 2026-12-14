import { useState } from 'react'
import { pathOf, useWrite, type Item, type Library } from '../api'
import { useI18n } from '../i18n'
import { Actions, Modal } from '../ui'

type Target = { video: Item } | { library: Library; count: number }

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
  const request =
    'video' in target
      ? {
          path: '/videos/' + target.video.id,
          data: { revision: target.video.updated_at, version: target.video.source_version },
        }
      : {
          path: '/libraries/' + target.library.id + '/missing',
          data: { revision: target.library.updated_at, count: target.count },
        }
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        if (remove.isPending) return
        remove.mutate({ ...request, method: 'DELETE' }, { onSuccess: onDeleted ?? close })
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
        disabled={remove.isPending}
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
