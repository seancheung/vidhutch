import { useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { ChevronDown, FolderHeart, FolderPlus, Pencil, RotateCcw, Save, Trash2 } from 'lucide-react'
import { useData, useWrite } from '../api'
import { useI18n } from '../i18n'
import { Actions, Button, Input, Menu, MenuAction, Modal, Problem } from '../ui'
import { collectionQuery } from '../filters'

type Collection = { id: number; name: string; query: string; revision: number }
type Mode = 'create' | 'rename' | 'update' | 'delete'

const useCollections = () => useData<Collection[]>('/collections')
const url = (item: Collection) => '/?collection=' + item.id + '&' + item.query

export function CollectionLinks() {
  const { t } = useI18n()
  const { data } = useCollections()
  const loc = useLocation()
  const current = loc.pathname === '/' && new URLSearchParams(loc.search).get('collection')
  if (!data?.length) return null
  return (
    <div className="sidebar-collections">
      <div className="collection-links">
        <h3>{t('collections')}</h3>
        {data.map((item) => (
          <Link
            key={item.id}
            title={item.name}
            className={String(item.id) === current ? 'active' : ''}
            to={url(item)}
          >
            <FolderHeart />
            <span className="truncate">{item.name}</span>
          </Link>
        ))}
      </div>
    </div>
  )
}

type Draft = { mode: Mode; item?: Collection; query: string }
export function Collections({ params, disabled }: { params: URLSearchParams; disabled: boolean }) {
  const { t } = useI18n()
  const navigate = useNavigate()
  const { data = [], error } = useCollections()
  const active = data.find((item) => String(item.id) === params.get('collection'))
  const query = collectionQuery(params)
  const dirty = active && query !== collectionQuery(new URLSearchParams(active.query))
  const [draft, edit] = useState<Draft>()
  const start = (mode: Mode) => edit({ mode, item: mode === 'create' ? undefined : active, query })
  return (
    <div className="collection-tools">
      <Menu
        trigger={
          <Button
            title={active?.name ?? t('collections')}
            aria-label={t('collections')}
            aria-pressed={!!active}
          >
            <FolderHeart />
            <span className="truncate">{active?.name ?? t('collections')}</span>
            {dirty && <i aria-label={t('collection.changed')} />}
            <ChevronDown />
          </Button>
        }
      >
        <div className="collection-menu">
          <MenuAction disabled={disabled} onSelect={() => start('create')}>
            <FolderPlus size={16} />
            {t('collection.create')}
          </MenuAction>
          {active && (
            <>
              <MenuAction disabled={!dirty || disabled} onSelect={() => start('update')}>
                <Save size={16} />
                {t('collection.update')}
              </MenuAction>
              {dirty && (
                <MenuAction onSelect={() => navigate(url(active))}>
                  <RotateCcw size={16} />
                  {t('collection.restore')}
                </MenuAction>
              )}
              <MenuAction onSelect={() => start('rename')}>
                <Pencil size={16} />
                {t('collection.rename')}
              </MenuAction>
              <MenuAction onSelect={() => start('delete')}>
                <Trash2 size={16} />
                {t('collection.delete')}
              </MenuAction>
            </>
          )}
          {!!data.length && <div className="separator" />}
          {data.map((item) => (
            <MenuAction key={item.id} onSelect={() => navigate(url(item))}>
              <FolderHeart size={16} />
              <span className={active?.id === item.id ? 'accent' : ''}>{item.name}</span>
            </MenuAction>
          ))}
          <Problem error={error} />
        </div>
      </Menu>
      {draft && <CollectionEditor {...draft} close={() => edit(undefined)} />}
    </div>
  )
}

function CollectionEditor({ mode, item, query, close }: Draft & { close: () => void }) {
  const { t } = useI18n()
  const navigate = useNavigate()
  const [name, setName] = useState(item?.name ?? '')
  const write = useWrite<Collection>((saved) => {
    close()
    if (mode === 'rename') return
    navigate(mode === 'delete' ? '/' : url(saved), { replace: true })
  })
  const remove = mode === 'delete'
  const submit = () => {
    write.mutate({
      method: remove ? 'DELETE' : item ? 'PATCH' : 'POST',
      path: item ? '/collections/' + item.id : '/collections',
      data: remove
        ? { revision: item?.revision }
        : { name: name.trim(), query: mode === 'rename' ? item?.query : query, revision: item?.revision },
    })
  }
  return (
    <Modal open title={t('collection.' + mode)} onClose={close}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        {(mode === 'create' || mode === 'rename') && (
          <label>
            {t('name')}
            <Input required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
          </label>
        )}
        {mode !== 'rename' && <p>{t('collection.' + mode + 'Hint', { name })}</p>}
        <Actions
          close={close}
          save={t(remove ? 'delete' : 'save')}
          danger={remove}
          disabled={!name.trim() || write.isPending}
          error={write.error}
        />
      </form>
    </Modal>
  )
}
