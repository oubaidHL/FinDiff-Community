// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { HardDriveUpload } from 'lucide-react'
import { destinationsApi, type Destination } from '@/api/destinations'

// Pick the storage places a finished dump is copied to. Saved destinations are managed in the Storage tab.
export default function DestinationPicker({ value, onChange }: { value: string[]; onChange: (ids: string[]) => void }) {
  const { t } = useTranslation()
  const [list, setList] = useState<Destination[] | null>(null)
  useEffect(() => {
    destinationsApi.list().then(setList).catch(() => setList([]))
  }, [])
  if (list === null) return null
  return (
    <fieldset className="rounded-md border border-border p-3">
      <legend className="flex items-center gap-1 px-1 text-sm font-medium">
        <HardDriveUpload size={15} aria-hidden="true" />
        {t('dumps.storage.sendTo')}
      </legend>
      {list.length === 0 ? (
        <p className="text-xs text-muted-foreground">{t('dumps.storage.noneYet')}</p>
      ) : (
        <div className="space-y-1.5">
          {list.map((d) => (
            <label key={d.id} className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={value.includes(d.id)}
                onChange={(e) => onChange(e.target.checked ? [...value, d.id] : value.filter((x) => x !== d.id))}
              />
              <span>{d.name}</span>
              <span className="text-xs text-muted-foreground">{t(`dumps.storage.kinds.${d.kind}`)}</span>
              {d.last_status === 'error' && <span className="text-xs text-diff-delete">{t('dumps.storage.lastFailed')}</span>}
            </label>
          ))}
          <p className="text-xs text-muted-foreground">{t('dumps.storage.sendHelp')}</p>
        </div>
      )}
    </fieldset>
  )
}
