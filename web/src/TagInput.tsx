import { useState } from 'react'
import { Plus, X } from 'lucide-react'
import { useData } from './api'
import { useI18n } from './i18n'
import { Button, Input } from './ui'

const suggestionLimit = 5
// Match the ASCII case folding of the database's NOCASE tag names.
const tagKey = (name: string) => name.replace(/[A-Z]/g, (letter) => letter.toLowerCase())

export function useTagInput(initial: string[] = []) {
  const { t } = useI18n()
  const [tags, setTags] = useState(initial)
  const [input, type] = useState('')
  const selected = new Set(tags.map(tagKey))
  const query = new URLSearchParams({ q: input.trim(), limit: String(selected.size + suggestionLimit) })
  const suggestions = useData<{ id: number; name: string }[]>('/tags?' + query)
  const withTag = (name: string) => (name && !selected.has(tagKey(name)) ? [...tags, name] : tags)
  const add = (v: string) => {
    setTags(withTag(v.trim()))
    type('')
  }
  return {
    tags: withTag(input.trim()),
    fields: (
      <>
        <label>
          {t('tags')}
          <Input
            placeholder={t('tagHelp')}
            value={input}
            onChange={(e) => type(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
                e.preventDefault()
                add(input)
              }
            }}
          />
        </label>
        <div className="row flex-wrap">
          {input.trim() && (
            <Button className="chip" onClick={() => add(input)}>
              <Plus />
              {t('addTag')}
            </Button>
          )}
          {tags.map((v) => (
            <Button key={v} className="chip" onClick={() => setTags(tags.filter((x) => x !== v))}>
              {v}
              <X />
            </Button>
          ))}
        </div>
        <div className="row flex-wrap mt-3">
          {suggestions.data
            ?.filter((item) => !selected.has(tagKey(item.name)))
            .slice(0, suggestionLimit)
            .map((item) => (
              <Button
                key={item.id}
                variant="ghost"
                className="small max-w-full"
                onClick={() => add(item.name)}
              >
                <Plus />
                <span className="truncate" title={item.name}>
                  {item.name}
                </span>
              </Button>
            ))}
        </div>
      </>
    ),
  }
}
