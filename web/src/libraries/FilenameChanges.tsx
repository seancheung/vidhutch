import { useQuery } from '@tanstack/react-query'
import { api, useWrite } from '../api'
import { useI18n } from '../i18n'
import { Button, Loading, Problem } from '../ui'

type Change = { filename: string } & (
  { tags: string[] } | { current: string; extracted: string; edited: boolean }
)
type Preview = { name: string; items: Change[]; token: string }
type Props = { video: number; mode: 'extractTitle' | 'extractTags'; close: () => void }

export default function FilenameChanges({ video, mode, close }: Props) {
  const { t } = useI18n()
  const apply = useWrite(close)
  const tags = mode === 'extractTags'
  const path = '/videos/' + video + (tags ? '/tags/' : '/titles/')
  // The token binds the confirmation to the changes shown in this dialog.
  const { data, error, refetch, isFetching } = useQuery({
    queryKey: ['filename-preview', path],
    queryFn: ({ signal }) => api<Preview>(path + 'preview', 'GET', undefined, signal),
    staleTime: Infinity,
    gcTime: 0,
  })
  if (error) return <Problem error={error} retry={refetch} />
  if (!data) return <Loading />

  const item = data.items[0]
  const overwrite = item && 'edited' in item && item.edited
  function refreshPreview() {
    apply.reset()
    void refetch()
  }
  return (
    <>
      <p>{t(mode + 'Hint', { name: data.name })}</p>
      {overwrite && <p className="warning">{t('overwriteEditedTitle')}</p>}
      {item ? (
        <div className="filename-changes" aria-busy={isFetching}>
          <table>
            <thead>
              <tr>
                <th>{t(tags ? 'original' : 'currentTitle')}</th>
                <th>{t(tags ? 'tagsToAdd' : 'newTitle')}</th>
              </tr>
            </thead>
            <tbody>
              <tr title={item.filename}>
                {'tags' in item ? (
                  <>
                    <td>{item.filename}</td>
                    <td>
                      <div className="flex flex-wrap gap-1">
                        {item.tags.map((tag) => (
                          <span key={tag} className="badge accent">
                            {tag}
                          </span>
                        ))}
                      </div>
                    </td>
                  </>
                ) : (
                  <>
                    <td>
                      {item.edited && <span className="badge warning mr-2">{t('editedTitle')}</span>}
                      <span>{item.current}</span>
                    </td>
                    <td>{item.extracted}</td>
                  </>
                )}
              </tr>
            </tbody>
          </table>
        </div>
      ) : (
        <div className="muted py-6 text-center">{t(tags ? 'noTagsToAdd' : 'noTitleChanges')}</div>
      )}
      <Problem error={apply.error} retry={refreshPreview} />
      <div className="row justify-end mt-4 flex-wrap">
        <Button disabled={apply.isPending} onClick={close}>
          {t(item ? 'cancel' : 'close')}
        </Button>
        <Button
          variant={overwrite ? 'danger' : 'primary'}
          disabled={!item || isFetching || apply.isPending || apply.error?.message === 'conflict'}
          onClick={() => apply.mutate({ path: path + 'extract', data: { token: data.token } })}
        >
          {t(mode)}
        </Button>
      </div>
    </>
  )
}
