import { type ComponentProps, type ReactNode, useId, useRef, forwardRef } from 'react'
import { Dialog as D, Select as S, DropdownMenu as M, Switch as W } from 'radix-ui'
import {
  type LucideIcon,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  X,
  AlertCircle,
  Heart,
  LoaderCircle,
} from 'lucide-react'
import { useI18n } from './i18n'
import { type Item, useWrite } from './api'

export const Button = forwardRef<
  HTMLButtonElement,
  ComponentProps<'button'> & { variant?: 'bare' | 'ghost' | 'default' | 'primary' | 'danger' }
>(({ className = '', type = 'button', variant = 'default', ...props }, ref) => (
  <button
    ref={ref}
    type={type}
    className={variant === 'bare' ? className : `btn ${variant} ${className}`}
    {...props}
  />
))
type Option = { value: string; label: string }
export function Select({
  label,
  icon: Icon,
  value,
  items,
  onChange,
  disabled,
  className = '',
}: {
  label: string
  icon?: LucideIcon
  value: string
  items: Option[]
  onChange: (v: string) => void
  disabled?: boolean
  className?: string
}) {
  return (
    <S.Root value={value} onValueChange={onChange} disabled={disabled}>
      <S.Trigger aria-label={label} title={label} className={'btn field select ' + className}>
        {Icon && <Icon aria-hidden="true" />}
        <S.Value />
        <S.Icon>
          <ChevronDown size={15} />
        </S.Icon>
      </S.Trigger>
      <S.Portal>
        <S.Content position="popper" sideOffset={5} collisionPadding={8} className="popover">
          <S.Viewport>
            {items.map((opt) => (
              <S.Item key={opt.value} value={opt.value} className="option">
                <S.ItemText>{opt.label}</S.ItemText>
                <S.ItemIndicator>
                  <Check size={15} />
                </S.ItemIndicator>
              </S.Item>
            ))}
          </S.Viewport>
        </S.Content>
      </S.Portal>
    </S.Root>
  )
}
export function Input(props: ComponentProps<'input'>) {
  return <input {...props} className={'field input ' + (props.className || '')} />
}
type SwitchProps = {
  label: string
  checked: boolean
  onChange: (v: boolean) => void
  disabled?: boolean
}
export function Switch({
  label,
  describedBy,
  checked,
  onChange,
  disabled,
}: SwitchProps & { describedBy?: string }) {
  return (
    <W.Root
      aria-label={label}
      aria-describedby={describedBy}
      className="switch"
      checked={checked}
      onCheckedChange={onChange}
      disabled={disabled}
    >
      <W.Thumb />
    </W.Root>
  )
}
export function SwitchField({ hint, ...props }: SwitchProps & { hint: string }) {
  const id = useId()
  return (
    <div className="switch-field">
      <label>
        {props.label}
        <Switch {...props} describedBy={id} />
      </label>
      <p id={id} className="small">
        {hint}
      </p>
    </div>
  )
}
export function Menu({
  trigger,
  children,
  align = 'end',
}: {
  trigger: ReactNode
  children: ReactNode
  align?: 'start' | 'end'
}) {
  return (
    <M.Root>
      <M.Trigger asChild>{trigger}</M.Trigger>
      <M.Portal>
        <M.Content className="popover" sideOffset={6} collisionPadding={8} align={align}>
          {children}
        </M.Content>
      </M.Portal>
    </M.Root>
  )
}
export function MenuAction({
  onSelect,
  children,
  disabled,
}: {
  onSelect: () => void
  children: ReactNode
  disabled?: boolean
}) {
  return (
    <M.Item onSelect={onSelect} disabled={disabled} className="option">
      {children}
    </M.Item>
  )
}
export function MenuCheckbox({
  text,
  checked,
  disabled,
  onChange,
  children,
}: {
  text: string
  checked: boolean
  disabled?: boolean
  onChange: (checked: boolean) => void
  children: ReactNode
}) {
  return (
    <M.CheckboxItem
      textValue={text}
      className="option multi"
      checked={checked}
      disabled={disabled}
      onCheckedChange={onChange}
      onSelect={(e) => e.preventDefault()}
    >
      <span className="checkbox">
        <M.ItemIndicator>
          <Check size={14} />
        </M.ItemIndicator>
      </span>
      {children}
    </M.CheckboxItem>
  )
}
export function Modal({
  open,
  title,
  children,
  onClose,
  wide = false,
  editor = false,
}: {
  open: boolean
  title: string
  children: ReactNode
  onClose: () => void
  wide?: boolean
  editor?: boolean
}) {
  const { t } = useI18n()
  const previous = useRef<HTMLElement | null>(null)
  return (
    <D.Root
      open={open}
      onOpenChange={(v) => {
        if (!v) onClose()
      }}
    >
      <D.Portal>
        <D.Overlay className="backdrop" />
        <D.Content
          className={'dialog' + (wide ? ' wide' : '') + (editor ? ' editor' : '')}
          aria-describedby={undefined}
          onOpenAutoFocus={(e) => {
            previous.current = document.activeElement as HTMLElement
            const input = (e.target as HTMLElement).querySelector<HTMLInputElement>('input:not(:disabled)')
            if (input) {
              e.preventDefault()
              input.focus()
            }
          }}
          onCloseAutoFocus={(e) => {
            if (previous.current?.isConnected) {
              e.preventDefault()
              previous.current.focus()
            }
          }}
        >
          <header className="row justify-between">
            <D.Title>{title}</D.Title>
            <D.Close asChild>
              <Button variant="ghost" aria-label={t('close')} className="icon">
                <X />
              </Button>
            </D.Close>
          </header>
          {editor ? children : <div className="dialog-body">{children}</div>}
        </D.Content>
      </D.Portal>
    </D.Root>
  )
}
export function Actions({
  close,
  save,
  disabled,
  error,
  danger = false,
}: {
  close: () => void
  save: string
  disabled?: boolean
  error?: Error | null
  danger?: boolean
}) {
  const { t } = useI18n()
  return (
    <>
      <Problem error={error} />
      <div className="row justify-end mt-5">
        <Button onClick={close}>{t('cancel')}</Button>
        <Button variant={danger ? 'danger' : 'primary'} type="submit" disabled={disabled}>
          {save}
        </Button>
      </div>
    </>
  )
}
export function Problem({ error, retry }: { error?: Error | null; retry?: () => void }) {
  const { t } = useI18n()
  return error ? (
    <div className="notice warning" role="alert">
      <AlertCircle />
      {t('error.' + error.message)}
      {retry && <Button onClick={retry}>{t('retry')}</Button>}
    </div>
  ) : null
}
export function Loading() {
  const { t } = useI18n()
  return (
    <div role="status" className="row justify-center p-8 muted">
      <LoaderCircle className="animate-spin" />
      {t('loading')}
    </div>
  )
}
export function Pager({
  allowJump = false,
  total,
  page,
  setPage,
  limit = 60,
}: {
  allowJump?: boolean
  total: number
  page: number
  setPage: (n: number) => void
  limit?: number
}) {
  const { t } = useI18n(),
    pages = Math.ceil(total / limit)
  return pages > 1 || page > 1 ? (
    <div className="row justify-center pager flex-wrap">
      <Button aria-label={t('prev')} className="icon" disabled={page <= 1} onClick={() => setPage(page - 1)}>
        <ChevronLeft />
      </Button>
      {t('page', { page, pages })}
      <Button
        className="icon"
        aria-label={t('next')}
        disabled={page >= pages}
        onClick={() => setPage(page + 1)}
      >
        <ChevronRight />
      </Button>
      {allowJump && pages > 2 && (
        <form
          key={page}
          className="row"
          onSubmit={(event) => {
            event.preventDefault()
            const target = Number(new FormData(event.currentTarget).get('page'))
            if (target !== page) setPage(target)
          }}
        >
          <Input
            name="page"
            type="number"
            inputMode="numeric"
            min={1}
            max={pages}
            required
            placeholder={t('pageNumber')}
            aria-label={t('pageNumber')}
          />
          <Button type="submit">{t('goToPage')}</Button>
        </form>
      )}
    </div>
  ) : null
}
export function Favorite({ video }: { video: Item }) {
  const { t } = useI18n(),
    action = useWrite(),
    active = action.isPending ? !video.is_favorite : video.is_favorite,
    label = t(active ? 'unlike' : 'like')
  return (
    <>
      <Button
        className="icon heart"
        variant="ghost"
        aria-pressed={active}
        aria-label={label}
        title={label}
        disabled={action.isPending}
        onClick={() =>
          action.mutate({
            path: '/videos/' + video.id,
            method: 'PATCH',
            data: { favorite: active === false },
          })
        }
      >
        <Heart fill={active ? 'currentColor' : 'none'} />
      </Button>
      <Problem error={action.error} />
    </>
  )
}
export function GridPicker({
  rows,
  cols,
  onChange,
}: {
  rows: number
  cols: number
  onChange: (r: number, c: number) => void
}) {
  const { t } = useI18n(),
    items = options(4)
  return (
    <div className="row">
      <span className="grid-preview" style={{ gridTemplateColumns: `repeat(${cols},1fr)` }}>
        {Array.from({ length: rows * cols }, (_, i) => (
          <i key={i} />
        ))}
      </span>
      <Select label={t('rows')} items={items} value={String(rows)} onChange={(v) => onChange(+v, cols)} />×
      <Select label={t('cols')} items={items} value={String(cols)} onChange={(v) => onChange(rows, +v)} />
    </div>
  )
}
export const options = (max: number) =>
  Array.from({ length: max }, (_, i) => ({ label: String(i + 1), value: String(i + 1) }))
