import { useI18n } from './i18n'
import { Modal } from './ui'

export function LauncherHelp({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <Modal title={t('launcher')} open={open} onClose={onClose}>
      <div className="space-y-3">
        <p>{t('launcherHelp')}</p>
        <p>{t('launcherStandard')}</p>
        <code className="badge break-all">{window.location.origin}</code>
        <p className="notice warning">{t('launcherFullTrust')}</p>
        <p>{t('launcherRetry')}</p>
      </div>
    </Modal>
  )
}
