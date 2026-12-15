import { useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { Merge, Pencil, Search, Tag, Tags as TagsIcon, Trash2, X } from 'lucide-react'
import { type Page, useData, useWrite } from './api'
import { pageFrom, tagSearchURL } from './filters'
import { useI18n } from './i18n'
import { TagMerge } from './organize/TagMerge'
import { Actions, Button, Input, Loading, Modal, Pager, Problem } from './ui'

const limit = 30
export type ManagedTag = { id: number; name: string; video_count: number }
const actions = [
  ['renameTag', Pencil],
  ['mergeTag', Merge],
  ['deleteTag', Trash2],
] as const
type TagAction = { tag: ManagedTag; mode: (typeof actions)[number][0] }

function TagForm({ tag, mode, close }: TagAction & { close: () => void }) {
  const { t } = useI18n()
  const [name, setName] = useState(tag.name)
  const action = useWrite()
  const rename = mode === 'renameTag'
  const disabled = action.isPending || (rename && (!name.trim() || name.trim() === tag.name))
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        if (disabled) return
        action.mutate(
          {
            path: '/tags/' + tag.id,
            method: rename ? 'PATCH' : 'DELETE',
            data: { expected_name: tag.name, ...(rename && { name: name.trim() }) },
          },
          { onSuccess: close },
        )
      }}
    >
      <p>{t(mode + 'Hint', { name: tag.name })}</p>
      {rename && (
        <label>
          {t('tagName')}
          <Input
            value={name}
            disabled={action.isPending}
            aria-invalid={action.error?.message === 'tag_exists'}
            onChange={(event) => {
              setName(event.target.value)
              if (action.error) action.reset()
            }}
          />
        </label>
      )}
      <Actions
        close={close}
        save={t(rename ? 'save' : 'delete')}
        danger={!rename}
        disabled={disabled}
        error={action.error}
      />
    </form>
  )
}

export default function Tags() {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const query = params.get('q') ?? ''
  const page = pageFrom(params)
  const [draft, setDraft] = useState(query)
  const [composing, setComposing] = useState(false)
  const [dialog, setDialog] = useState<TagAction & { open: boolean }>()
  const close = () => setDialog((current) => current && { ...current, open: false })
  const scroll = useRef<HTMLElement>(null)
  const search = new URLSearchParams({ q: query, limit: String(limit), offset: String((page - 1) * limit) })
  const { data, error, refetch } = useData<Page<ManagedTag>>('/tags/manage?' + search)

  function setPage(next: number, replace = false) {
    const updated = new URLSearchParams(params)
    if (next > 1) updated.set('page', String(next))
    else updated.delete('page')
    setParams(updated, { replace })
  }
  useEffect(() => setDraft(query), [query])
  useEffect(() => {
    if (composing || draft === query) return
    const timer = window.setTimeout(() => setParams(draft ? { q: draft } : {}, { replace: true }), 250)
    return () => window.clearTimeout(timer)
  }, [composing, draft, query, setParams])
  useEffect(() => {
    scroll.current?.scrollTo(0, 0)
  }, [query, page])
  useEffect(() => {
    if (data && page > 1 && (page - 1) * limit >= data.total) {
      setPage(Math.max(1, Math.ceil(data.total / limit)), true)
    }
  }, [data, page])

  return (
    <section className="page" ref={scroll}>
      <header className="heading">
        <h1>{t('tags')}</h1>
        {data && <span className="count">{t('tagCount', { count: data.total })}</span>}
        <div className="toolbar ml-auto w-full sm:w-80">
          <div className="search field">
            <Search />
            <Input
              value={draft}
              aria-label={t('searchTags')}
              placeholder={t('searchTags')}
              onChange={(event) => setDraft(event.target.value)}
              onCompositionStart={() => setComposing(true)}
              onCompositionEnd={() => setComposing(false)}
            />
            {draft && (
              <Button variant="ghost" className="icon" aria-label={t('clear')} onClick={() => setDraft('')}>
                <X />
              </Button>
            )}
          </div>
        </div>
      </header>
      <Problem error={error} retry={refetch} />
      {!data ? (
        !error && <Loading />
      ) : data.items.length ? (
        <>
          <div className="panel tag-list">
            {data.items.map((tag) => (
              <article key={tag.id} className="record tag-record">
                <Link to={tagSearchURL(tag.name)} className="row min-w-0 justify-self-start hover:underline">
                  <Tag className="accent" />
                  <strong>{tag.name}</strong>
                </Link>
                <span className="muted tabular-nums">{t('total', { count: tag.video_count })}</span>
                <div className="row">
                  {actions.map(([mode, Icon]) => (
                    <Button
                      key={mode}
                      variant="ghost"
                      className="icon"
                      title={t(mode)}
                      aria-label={t(mode + 'Named', { name: tag.name })}
                      onClick={() => setDialog({ mode, tag, open: true })}
                    >
                      <Icon />
                    </Button>
                  ))}
                </div>
              </article>
            ))}
          </div>
          <Pager page={page} total={data.total} limit={limit} setPage={setPage} />
        </>
      ) : (
        <div className="blank">
          <TagsIcon />
          <strong>{t(query ? 'noMatchingTags' : 'noTags')}</strong>
          {!query && <p>{t('noTagsHint')}</p>}
        </div>
      )}
      {dialog && (
        <Modal open={dialog.open} title={t(dialog.mode)} onClose={close}>
          {dialog.mode === 'mergeTag' ? (
            <TagMerge key={dialog.tag.id} source={dialog.tag} close={close} />
          ) : (
            <TagForm key={dialog.mode + dialog.tag.id} tag={dialog.tag} mode={dialog.mode} close={close} />
          )}
        </Modal>
      )}
    </section>
  )
}
