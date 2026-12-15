import { useEffect, useId, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ChevronRight, Tag } from 'lucide-react'
import { api, useData, useWrite, type Page } from '../api'
import { useI18n } from '../i18n'
import type { ManagedTag } from '../tags'
import { Actions, Button, Input, Loading, Pager, Problem } from '../ui'

type Preview = {
  source_name: string
  target_name: string
  source_count: number
  target_count: number
  overlap: number
  token: string
}
type Props = { source: ManagedTag; close: () => void }
const limit = 7

export function TagMerge({ source, close }: Props) {
  const { t } = useI18n()
  const [target, choose] = useState<ManagedTag>()
  const [draft, setDraft] = useState('')
  const [query, setQuery] = useState('')
  const [composing, setComposing] = useState(false)
  const [page, setPage] = useState(1)
  const search = new URLSearchParams({
    exclude: String(source.id),
    q: query,
    limit: String(limit),
    offset: String((page - 1) * limit),
  })
  const { data, error, refetch } = useData<Page<ManagedTag>>('/tags/manage?' + search, !target)
  useEffect(() => {
    if (composing || draft === query) return
    const timer = window.setTimeout(() => {
      setQuery(draft)
      setPage(1)
    }, 200)
    return () => window.clearTimeout(timer)
  }, [draft, query, composing])
  useEffect(() => {
    if (data && page > 1 && (page - 1) * limit >= data.total)
      setPage(Math.max(1, Math.ceil(data.total / limit)))
  }, [data, page])

  if (target)
    return <ConfirmMerge source={source} target={target} close={close} back={() => choose(undefined)} />
  return (
    <>
      <p>{t('mergeTag.choose', { source: source.name })}</p>
      <label>
        {t('mergeTag.target')}
        <Input
          value={draft}
          placeholder={t('searchTags')}
          onChange={(event) => setDraft(event.target.value)}
          onCompositionStart={() => setComposing(true)}
          onCompositionEnd={() => setComposing(false)}
        />
      </label>
      <Problem error={error} retry={refetch} />
      {!data ? (
        !error && <Loading />
      ) : data.items.length ? (
        <>
          {data.items.map((tag) => (
            <Button
              key={tag.id}
              variant="ghost"
              className="candidate"
              disabled={query !== draft}
              onClick={() => choose(tag)}
            >
              <Tag className="accent" />
              <strong className="flex-1 font-medium text-white whitespace-pre-wrap">{tag.name}</strong>
              <span className="muted tabular-nums">{t('total', { count: tag.video_count })}</span>
              <ChevronRight />
            </Button>
          ))}
          <Pager page={page} total={data.total} limit={limit} setPage={setPage} />
        </>
      ) : (
        <p className="py-4 text-center">{t(query ? 'noMatchingTags' : 'mergeTag.noTargets')}</p>
      )}
      <div className="row justify-end mt-3">
        <Button onClick={close}>{t('cancel')}</Button>
      </div>
    </>
  )
}

function ConfirmMerge({ source, target, close, back }: Props & { target: ManagedTag; back: () => void }) {
  const { t } = useI18n()
  const action = useWrite()
  const path = '/tags/' + source.id + '/merge'
  // SSE refreshes must not replace the user's pending confirmation.
  const dialogId = useId()
  const { data, error, refetch } = useQuery({
    queryKey: ['tag-merge-preview', source.id, target.id, dialogId],
    queryFn: ({ signal }) => api<Preview>(path + '?target=' + target.id, 'GET', undefined, signal),
    staleTime: Infinity,
    gcTime: 0,
  })
  const stale = data && (data.source_name !== source.name || data.target_name !== target.name)
  const disabled = !data || !!error || stale || action.isPending || action.error?.message === 'conflict'
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        if (disabled || !data) return
        action.mutate({ path, data: { target: target.id, token: data.token } }, { onSuccess: close })
      }}
    >
      <div className="row justify-between">
        <strong className="font-medium">{target.name}</strong>
        <Button className="small" disabled={action.isPending} onClick={back}>
          {t('mergeTag.change')}
        </Button>
      </div>
      <Problem error={error} retry={refetch} />
      {stale ? (
        <Problem error={new Error('conflict')} />
      ) : data ? (
        <>
          <dl className="tabular-nums">
            {[
              ['mergeTag.source', data.source_count],
              ['mergeTag.target', data.target_count],
              ['mergeTag.shared', data.overlap],
              ['mergeTag.result', data.source_count + data.target_count - data.overlap],
            ].map(([label, count]) => (
              <div key={label}>
                <dt>{t(String(label))}</dt>
                <dd>{t('total', { count })}</dd>
              </div>
            ))}
          </dl>
          <p className="mt-4">{t('mergeTag.confirm', { source: source.name, target: target.name })}</p>
        </>
      ) : (
        !error && <Loading />
      )}
      <Actions close={close} save={t('mergeTag.submit')} disabled={disabled} error={action.error} />
    </form>
  )
}
