import { useState } from 'react'
import { type Item } from './api'
import { Modal } from './ui'

export type ThumbnailImage = { src: string; title: string; ratio: number }

export function useThumbnailImage(video: Item, mode: 'card' | 'detail') {
  const src = video.thumbnail_url
  const [result, setResult] = useState<{ src: string; ratio: number | null }>()
  const ratio = result?.src === src ? result.ratio : undefined
  if (!src || ratio === null) return { image: null, thumbnail: null }

  // A video poster doesn't expose image load events or the thumbnail's dimensions.
  const image = (
    <img
      key={src}
      src={src}
      alt=""
      hidden={mode === 'detail'}
      loading={mode === 'card' ? 'lazy' : 'eager'}
      onLoad={({ currentTarget }) =>
        setResult({ src, ratio: currentTarget.naturalWidth / currentTarget.naturalHeight })
      }
      onError={() => setResult({ src, ratio: null })}
    />
  )
  return { image, thumbnail: ratio ? { src, title: video.title, ratio } : null }
}

export function useThumbnailPreview() {
  const [preview, setPreview] = useState<ThumbnailImage & { open: boolean }>()
  const show = (image: ThumbnailImage) => setPreview({ ...image, open: true })
  const dialog = preview && (
    <Modal open={preview.open} title={preview.title} onClose={() => setPreview({ ...preview, open: false })}>
      <img
        className="thumbnail-preview"
        src={preview.src}
        alt={preview.title}
        style={{ width: `min(94vw, calc((100dvh - 96px) * ${preview.ratio}))` }}
      />
    </Modal>
  )
  return { show, dialog }
}
