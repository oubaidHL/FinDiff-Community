// SPDX-License-Identifier: AGPL-3.0-only

import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import PageHeader from '@/components/layout/PageHeader'

export default function NotFoundPage() {
  const { t } = useTranslation()
  return (
    <div>
      <PageHeader title={t('notFound.title')} description={t('notFound.body')} />
      <div className="px-4 py-4 md:px-8 md:py-6">
        <Link to="/" className="inline-block rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90">
          {t('notFound.back')}
        </Link>
      </div>
    </div>
  )
}
