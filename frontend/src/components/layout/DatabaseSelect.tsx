// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { databasesApi, type MonitoredDatabase } from '@/api/databases'

export function useDatabases() {
  const [databases, setDatabases] = useState<MonitoredDatabase[]>([])
  const [loading, setLoading] = useState(true)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    databasesApi
      .list()
      .then(setDatabases)
      .catch(() => setFailed(true))
      .finally(() => setLoading(false))
  }, [])

  return { databases, loading, failed }
}

export default function DatabaseSelect({
  databases,
  value,
  onChange,
  label,
}: {
  databases: MonitoredDatabase[]
  value: string
  onChange: (id: string) => void
  label?: string // when a page has more than one
}) {
  const { t } = useTranslation()
  return (
    <select
      aria-label={label ?? t('filters.database')}
      value={value}
      onChange={(e) => onChange(e.target.value)}
      className="max-w-full min-w-0 truncate rounded-md border border-border bg-background px-3 py-1.5 text-sm text-foreground outline-none ring-primary/40 focus:ring-2"
    >
      <option value="" disabled>
        {t('common.selectDatabase')}
      </option>
      {databases.map((d) => (
        <option key={d.id} value={d.id}>
          {d.name}
        </option>
      ))}
    </select>
  )
}
