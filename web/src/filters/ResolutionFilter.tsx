import { Monitor } from 'lucide-react'
import { resolutionBands, type ResolutionBand } from '../filters'
import { useI18n } from '../i18n'
import { Button, Menu, MenuAction, MenuCheckbox } from '../ui'

type Props = {
  selected: ResolutionBand[]
  onChange: (bands: ResolutionBand[]) => void
}

export function ResolutionFilter({ selected, onChange }: Props) {
  const { t } = useI18n()
  const label = (band: ResolutionBand) => t('filter.resolution.' + band)
  const active = selected.length > 0
  const summary = selected.map(label).join(' · ')
  return (
    <Menu
      trigger={
        <Button
          className="icon resolution-filter"
          aria-label={t('filter.resolution')}
          aria-pressed={active}
          title={active ? t('resolution') + ' · ' + summary : t('filter.resolution')}
        >
          <Monitor />
          {active && <span aria-hidden="true">{selected.length}</span>}
        </Button>
      }
    >
      <div className="resolution-menu">
        <div className="row">
          <span className="muted">{t('resolution')}</span>
          <MenuAction disabled={!active} onSelect={() => onChange([])}>
            {t('filter.reset')}
          </MenuAction>
        </div>
        {resolutionBands.map((band) => (
          <MenuCheckbox
            key={band}
            text={label(band)}
            checked={selected.includes(band)}
            onChange={(checked) =>
              onChange(checked ? [...selected, band] : selected.filter((value) => value !== band))
            }
          >
            {label(band)}
          </MenuCheckbox>
        ))}
      </div>
    </Menu>
  )
}
