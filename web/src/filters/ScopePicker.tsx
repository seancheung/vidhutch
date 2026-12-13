import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Popover } from 'radix-ui'
import {
  Check,
  ChevronDown,
  ChevronRight,
  CircleAlert,
  FolderClosed,
  Library as LibraryIcon,
  Minus,
  Search,
  X,
} from 'lucide-react'
import type { Library, Root } from '../api'
import {
  catalog,
  scopeState,
  searchCatalog,
  validID,
  type LibraryChoice,
  type Scope,
  type Selection,
} from '../filters'
import { useI18n } from '../i18n'
import { Button, Input } from '../ui'

const all: Selection = { library: [], root: [] }
type Translate = ReturnType<typeof useI18n>['t']
type Checked = boolean | 'mixed'
type PickerProps = {
  libraries: Library[]
  roots: Root[]
  selection: Selection
  onApply: (value: Selection) => void
}

function counts(value: Selection, t: Translate) {
  return (['library', 'root'] as const)
    .filter((key) => value[key].length)
    .map((key) => t(`filter.${key}.selected`, { count: value[key].length }))
    .join(' · ')
}

function unknownName(kind: Scope, id: string, t: Translate) {
  return t(`filter.${kind}.${validID(id) ? 'stale' : 'invalid'}`, { id })
}

export function ScopePicker({ libraries, roots, selection, onApply }: PickerProps) {
  const { t } = useI18n()
  const groups = useMemo(() => catalog(libraries, roots), [libraries, roots])
  const { library, root } = selection
  const filtered = !!(library.length || root.length)
  const Icon = !library.length && root.length ? FolderClosed : LibraryIcon
  let label = counts(selection, t) || t('filter.library.all')
  if (library.length + root.length === 1) {
    label = library.length
      ? (groups.find((group) => group.id === library[0])?.name ?? unknownName('library', library[0], t))
      : (roots.find((folder) => String(folder.id) === root[0])?.name ?? unknownName('root', root[0], t))
  }
  return (
    <div className="scope-pickers">
      <Popover.Root>
        <Popover.Trigger asChild>
          <Button
            className="scope-picker"
            aria-label={t('filter.scope')}
            aria-pressed={filtered}
            title={label}
          >
            <Icon />
            <span>{label}</span>
            <ChevronDown />
          </Button>
        </Popover.Trigger>
        <Popover.Anchor className="scope-anchor" />
        <Popover.Portal>
          <Popover.Content
            className="popover scope-panel"
            aria-label={t('filter.scope')}
            align="start"
            sideOffset={6}
            collisionPadding={10}
          >
            <ScopePanel groups={groups} selection={selection} onApply={onApply} />
          </Popover.Content>
        </Popover.Portal>
      </Popover.Root>
      {filtered && (
        <Button
          className="icon scope-clear"
          title={t('filter.clearScope')}
          aria-label={t('filter.clearScope')}
          onClick={() => onApply(all)}
        >
          <X />
        </Button>
      )}
    </div>
  )
}

function Mark({ checked }: { checked: Checked }) {
  return (
    <span className="checkbox">
      {checked === 'mixed' ? <Minus size={14} /> : checked && <Check size={14} />}
    </span>
  )
}

function ScopePanel({
  groups,
  selection,
  onApply,
}: Pick<PickerProps, 'selection' | 'onApply'> & { groups: LibraryChoice[] }) {
  const { t, locale } = useI18n()
  const [draft, setDraft] = useState(selection)
  const [query, setQuery] = useState('')
  const [active, setActive] = useState('')
  const libraryList = useRef<HTMLDivElement>(null)
  const folderList = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    if (libraryList.current) libraryList.current.scrollTop = 0
  }, [query])
  useLayoutEffect(() => {
    if (folderList.current) folderList.current.scrollTop = 0
  }, [query, active])
  const searching = !!query.trim()
  const matches = useMemo(() => searchCatalog(groups, query), [groups, query])
  const visible = active ? matches.filter(({ group }) => group.id === active) : matches
  const folders = visible.flatMap((entry) => entry.folders)
  const state = scopeState(groups, draft)
  const summary = counts(draft, t)
  const allLibraries = t('filter.library.all')
  const allFolders = t(searching ? 'filter.matches' : 'filter.root.all')
  const browse = (value: string) => {
    setQuery(value)
    setActive('')
  }

  function libraryRow(group?: LibraryChoice) {
    const id = group?.id ?? ''
    const name = group?.name ?? allLibraries
    const checked = group ? state.libraryState(group) : !summary
    return (
      <div className="scope-library" key={id} data-active={id === active}>
        <button
          role="checkbox"
          aria-label={name}
          aria-checked={checked}
          onClick={() => setDraft(group ? state.toggleLibrary(group) : all)}
        >
          <Mark checked={checked} />
        </button>
        <button aria-label={name} aria-current={id === active} title={name} onClick={() => setActive(id)}>
          <span className="truncate">{name}</span>
          {group && <span className="scope-count">{group.count.toLocaleString(locale)}</span>}
          <ChevronRight size={15} />
        </button>
      </div>
    )
  }

  function missing(kind: Scope) {
    if (active || searching || !draft[kind].length) return null
    const known = new Set((kind === 'library' ? groups : folders).map((item) => item.id))
    return draft[kind]
      .filter((id) => !known.has(id))
      .map((id) => (
        <button
          key={id}
          className="scope-folder warning"
          role="checkbox"
          aria-checked="true"
          onClick={() => setDraft({ ...draft, [kind]: draft[kind].filter((value) => value !== id) })}
        >
          <Mark checked />
          <span className="truncate">{unknownName(kind, id, t)}</span>
        </button>
      ))
  }

  const showAll = !active && !searching
  const checked = showAll && !summary ? true : state.checked(folders)
  const selectAll = () => {
    if (showAll) setDraft(all)
    else if (!searching) setDraft(state.toggleLibrary(visible[0].group))
    else setDraft(state.toggleFolders(folders))
  }
  return (
    <>
      <div className="search field">
        <Search />
        <Input
          value={query}
          aria-label={t('filter.scopeSearch')}
          placeholder={t('filter.scopeSearch')}
          onChange={(event) => browse(event.target.value)}
        />
        {query && (
          <Button className="icon small" variant="ghost" aria-label={t('clear')} onClick={() => browse('')}>
            <X />
          </Button>
        )}
      </div>
      <div className="scope-columns">
        <section aria-label={t('filter.library.label')}>
          <h3>
            <LibraryIcon />
            {t('filter.library.label')}
          </h3>
          {libraryRow()}
          <div className="scope-scroll" ref={libraryList}>
            {missing('library')}
            {matches.map(({ group }) => libraryRow(group))}
            {!matches.length && <p>{t(searching ? 'filter.noMatches' : 'filter.library.empty')}</p>}
          </div>
        </section>
        <section aria-label={t('filter.root.label')}>
          <h3>
            <FolderClosed />
            {t('filter.root.label')}
          </h3>
          <button
            className="scope-folder"
            role="checkbox"
            aria-checked={checked}
            disabled={!folders.length}
            onClick={selectAll}
          >
            <Mark checked={checked} />
            <span className="truncate">{allFolders}</span>
          </button>
          <div className="scope-scroll" ref={folderList}>
            {missing('root')}
            {visible.map(
              ({ group, folders }) =>
                folders.length > 0 && (
                  <div key={group.id}>
                    {!active && (
                      <div className="scope-group truncate" title={group.name}>
                        {group.name}
                      </div>
                    )}
                    {folders.map((folder) => (
                      <button
                        className="scope-folder"
                        key={folder.id}
                        role="checkbox"
                        aria-label={folder.name}
                        aria-checked={state.folders.has(folder.id)}
                        title={folder.name}
                        onClick={() => setDraft(state.toggleFolders([folder]))}
                      >
                        <Mark checked={state.folders.has(folder.id)} />
                        <span className="truncate">{folder.name}</span>
                        {folder.issue && (
                          <span className="warning" title={t('filter.' + folder.issue)}>
                            <CircleAlert size={14} />
                          </span>
                        )}
                        <span className="scope-count">{folder.count.toLocaleString(locale)}</span>
                      </button>
                    ))}
                  </div>
                ),
            )}
            {!folders.length && <p>{t(searching ? 'filter.noMatches' : 'filter.root.empty')}</p>}
          </div>
        </section>
      </div>
      <footer>
        <span aria-live="polite">
          {summary ? t('filter.selected', { selection: summary }) : allLibraries}
        </span>
        <Button
          variant="ghost"
          onClick={() => {
            setDraft(all)
            browse('')
          }}
        >
          {t('filter.reset')}
        </Button>
        <Popover.Close asChild>
          <Button variant="primary" onClick={() => onApply(draft)}>
            {t('filter.apply')}
          </Button>
        </Popover.Close>
      </footer>
    </>
  )
}
