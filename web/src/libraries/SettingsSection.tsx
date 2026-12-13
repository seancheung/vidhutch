import { useId, type ReactNode } from 'react'
import { ChevronDown } from 'lucide-react'
import { Button } from '../ui'

export function SettingsSection({
  label,
  badge,
  open,
  onChange,
  error,
  children,
}: {
  label: string
  badge: string | number | string[]
  open: boolean
  onChange: (open: boolean) => void
  error?: string
  children: ReactNode
}) {
  const id = useId()
  const badges = Array.isArray(badge) ? badge : [badge]
  return (
    <section className="lib-settings">
      <h3>
        <Button
          variant="bare"
          className="row lib-settings-toggle"
          aria-expanded={open}
          aria-controls={open ? id : undefined}
          aria-label={label}
          aria-description={badges.join(' · ')}
          onClick={() => onChange(!open)}
        >
          <span className="row flex-wrap">
            {label}
            {badges.map((item) => (
              <span className="count whitespace-nowrap" key={item}>
                {item}
              </span>
            ))}
          </span>
          <ChevronDown className="ml-auto muted" />
        </Button>
      </h3>
      {open ? (
        <div id={id}>{children}</div>
      ) : (
        error && (
          <p className="warning" role="alert">
            {error}
          </p>
        )
      )}
    </section>
  )
}
