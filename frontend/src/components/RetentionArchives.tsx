// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Download } from 'lucide-react'
import { settingsApi, type RetentionArchive } from '@/api/settings'
import { formatBytes } from '@/lib/dumpUtils'

// The zips written before old history was deleted. Bump `refresh` to read the list again.
export default function RetentionArchives({ refresh }: { refresh: number }) {
  const { t } = useTranslation()
  const [archives, setArchives] = useState<RetentionArchive[]>([])

  useEffect(() => {
    settingsApi.listArchives().then(setArchives).catch(() => setArchives([]))
  }, [refresh])

  if (archives.length === 0) return null
  return (
    <div className="mt-4 border-t border-border pt-3">
      <h3 className="text-sm font-medium text-foreground">{t('archives.archives')}</h3>
      <p className="mb-2 text-xs text-muted-foreground">{t('archives.archivesDesc')}</p>
      <ul className="max-h-48 space-y-1 overflow-y-auto">
        {archives.map((a) => (
          <li key={a.name}>
            <a href={settingsApi.archiveUrl(a.name)} className="inline-flex items-center gap-1.5 text-sm text-primary hover:underline">
              <Download size={12} /> {new Date(a.created_at).toLocaleString()} ({formatBytes(a.bytes)})
            </a>
          </li>
        ))}
      </ul>
    </div>
  )
}
