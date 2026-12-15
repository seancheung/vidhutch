import { create } from 'zustand'
import { persist } from 'zustand/middleware'
import en from './locales/en.json'
import zh from './locales/zh-CN.json'
import playerEn from './player/en.json'
import playerZh from './player/zh-CN.json'
import librariesEn from './libraries/en.json'
import librariesZh from './libraries/zh-CN.json'
import filtersEn from './filters/en.json'
import filtersZh from './filters/zh-CN.json'
import organizeEn from './organize/en.json'
import organizeZh from './organize/zh-CN.json'
import duplicatesEn from './duplicates/en.json'
import duplicatesZh from './duplicates/zh-CN.json'

type Locale = 'en' | 'zh-CN'
export const messages: Record<Locale, Record<string, string>> = {
  en: { ...en, ...playerEn, ...librariesEn, ...filtersEn, ...organizeEn, ...duplicatesEn },
  'zh-CN': { ...zh, ...playerZh, ...librariesZh, ...filtersZh, ...organizeZh, ...duplicatesZh },
}
export const languages = [
  { value: 'en', label: en.native },
  { value: 'zh-CN', label: zh.native },
]
export function matchLanguage(preferences: readonly string[]): Locale {
  for (const pref of preferences) {
    if (/^en(-|$)/i.test(pref)) return 'en'
    if (/^zh(-(?:cn|hans|sg)(-|$)|$)/i.test(pref)) return 'zh-CN'
  }
  return 'en'
}
export type CardSize = 'smaller' | 'small' | 'medium' | 'large' | 'larger'
interface Pref {
  locale: Locale
  view: string
  cardSize: CardSize
  sidebarCollapsed: boolean
  showCollectionsInSidebar: boolean
  player: string
  update: (v: Partial<Omit<Pref, 'update'>>) => void
}
export const usePrefs = create<Pref>()(
  persist(
    (set) => ({
      locale: matchLanguage(globalThis.navigator?.languages || []),
      view: 'grid',
      cardSize: 'medium',
      sidebarCollapsed: false,
      showCollectionsInSidebar: true,
      player: 'mpv',
      update: (v) => set(v),
    }),
    { name: 'vidhutch.preferences' },
  ),
)
type Params = Record<string, string | number>
export function translate(locale: Locale, key: string, params: Params = {}) {
  const { count } = params
  if (typeof count === 'number' && messages.en[key + '.other']) {
    key += '.' + new Intl.PluralRules(locale).select(count)
  }
  if (!Object.hasOwn(messages[locale], key)) {
    if (import.meta.env.DEV) console.warn('Missing translation', key)
    if (!Object.hasOwn(messages.en, key)) return messages[locale]['error.generic']
  }
  return (messages[locale][key] ?? messages.en[key]).replace(/\{(\w+)\}/g, (_, k) =>
    typeof params[k] === 'number' ? params[k].toLocaleString(locale) : (params[k] ?? ''),
  )
}
export function useI18n() {
  const locale = usePrefs((s) => s.locale)
  return {
    locale,
    t: (key: string, params?: Params) => translate(locale, key, params),
    size: (bytes: number) => {
      const n = Math.max(0, Math.min(4, Math.floor(Math.log(bytes || 1) / Math.log(1024))))
      return new Intl.NumberFormat(locale, {
        style: 'unit',
        unit: ['byte', 'kilobyte', 'megabyte', 'gigabyte', 'terabyte'][n],
        maximumFractionDigits: 1,
      }).format(bytes / 1024 ** n)
    },
    date: (ms?: number | null) =>
      ms ? new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' }).format(ms) : '—',
  }
}
