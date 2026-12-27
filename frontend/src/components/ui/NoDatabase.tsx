// SPDX-License-Identifier: AGPL-3.0-only

import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Database } from 'lucide-react'
import EmptyState from './EmptyState'

// Shown on every page that works on one database when there is none to pick.
export default function NoDatabase() {
  const { t } = useTranslation()
  return (
    <EmptyState icon={Database} title={t('common.noDatabaseTitle')} body={t('common.noDatabaseBody')}>
      <Link to="/databases" className="rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90">
        {t('common.goToDatabases')}
      </Link>
    </EmptyState>
  )
}
