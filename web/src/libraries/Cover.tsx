import { useRef, useState } from 'react'
import { ImagePlus, Trash2 } from 'lucide-react'
import { useI18n } from '../i18n'
import { Button } from '../ui'

export function Cover({ url, id = 0 }: { url?: string | null; id?: number }) {
  const [failed, setFailed] = useState('')
  return (
    <div className="lib-cover" data-shade={id % 4} aria-hidden="true">
      {url && failed !== url ? (
        <img src={url} alt="" onError={() => setFailed(url)} />
      ) : (
        <svg viewBox="0 0 172 128" fill="none">
          <ellipse cx="88" cy="109" rx="60" ry="6" fill="#000" opacity=".26" />
          <path
            d="M26 36a8 8 0 0 1 8-8h31l11 10h58a8 8 0 0 1 8 8v55H34a8 8 0 0 1-8-8Z"
            fill="currentColor"
            opacity=".7"
          />
          <g transform="rotate(-11 92 53)">
            <rect x="49" y="21" width="82" height="61" rx="5" fill="#efe5cc" />
            <rect x="54" y="26" width="72" height="51" rx="2" fill="#594d4a" />
          </g>
          <g transform="rotate(8 100 57)">
            <rect x="60" y="23" width="82" height="61" rx="5" fill="#f9f1de" />
            <rect x="65" y="28" width="72" height="51" rx="2" fill="#4e6167" />
            <circle cx="115" cy="41" r="7" fill="#ffcd86" />
            <path d="M65 64 86 41 103 59 111 53 137 70v9H65Z" fill="#94b6af" />
            <path d="m65 68 17-9 12 8 19-13 24 13v12H65Z" fill="#2b383e" />
          </g>
          <path
            d="M25 61a7 7 0 0 1 7-8h38l8 7h67a7 7 0 0 1 7 8l-8 33a9 9 0 0 1-9 7H43a9 9 0 0 1-9-7Z"
            fill="currentColor"
          />
          <path
            d="M25 61a7 7 0 0 1 7-8h38l8 7h67a7 7 0 0 1 7 8"
            stroke="#fff"
            strokeOpacity=".34"
            strokeWidth="2"
          />
          <path
            d="M83 77a2 2 0 0 1 3-1.7l13 7a2 2 0 0 1 0 3.4l-13 7A2 2 0 0 1 83 91z"
            fill="#201c19"
            opacity=".78"
          />
        </svg>
      )}
    </div>
  )
}

export function CoverUpload({
  url,
  onChange,
  onReading,
}: {
  url?: string | null
  onChange: (value: string) => void
  onReading: (reading: boolean) => void
}) {
  const { t } = useI18n()
  const input = useRef<HTMLInputElement>(null)
  const [bad, setBad] = useState(false)

  async function read(file: File) {
    if (!['image/jpeg', 'image/png'].includes(file.type) || file.size > 4 * 1024 * 1024 || !file.size) {
      setBad(true)
      return
    }
    onReading(true)
    setBad(false)
    try {
      const data = await new Promise<string>((resolve, reject) => {
        const reader = new FileReader()
        reader.onload = () => resolve(String(reader.result))
        reader.onerror = reject
        reader.readAsDataURL(file)
      })
      const preview = new Image()
      preview.src = data
      await preview.decode()
      if (preview.naturalWidth * preview.naturalHeight > 16_000_000) {
        setBad(true)
        return
      }
      onChange(data)
    } catch {
      setBad(true)
    } finally {
      onReading(false)
    }
  }

  return (
    <div>
      <input
        ref={input}
        hidden
        type="file"
        accept="image/jpeg,image/png"
        aria-label={t('lib.cover')}
        onChange={(event) => {
          const file = event.currentTarget.files?.[0]
          event.currentTarget.value = ''
          if (file) void read(file)
        }}
      />
      <div className="row flex-wrap">
        <Button className="small" onClick={() => input.current?.click()}>
          <ImagePlus />
          {t(url ? 'lib.replace' : 'lib.cover')}
        </Button>
        {url && (
          <Button
            variant="ghost"
            className="small icon"
            title={t('lib.removeCover')}
            aria-label={t('lib.removeCover')}
            onClick={() => {
              setBad(false)
              onChange('')
            }}
          >
            <Trash2 />
          </Button>
        )}
        <span className="muted small">{t('lib.coverHint')}</span>
      </div>
      {bad && (
        <div className="warning small mt-2" role="alert">
          {t('lib.badCover')}
        </div>
      )}
    </div>
  )
}
