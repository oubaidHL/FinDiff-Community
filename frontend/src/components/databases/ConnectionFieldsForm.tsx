// SPDX-License-Identifier: AGPL-3.0-only

import { useTranslation } from 'react-i18next'
import { type Engine, type ConnectionFields, DEFAULT_PORTS, EXTRA_EXAMPLE } from '@/lib/connectionString'

const inputClass = 'w-full rounded-md border border-border bg-background px-3 py-1.5 text-sm text-foreground outline-none ring-primary/40 focus:ring-2'

// Structured, per-engine connection fields — host/port/database/credentials
// for the network engines, a plain file path for SQLite, and an extra
// service-name/SID toggle for Oracle — instead of asking for one opaque
// connection-string blob. Shared between the Add and Edit database forms.
export default function ConnectionFieldsForm({
  engine,
  fields,
  onChange,
}: {
  engine: Engine
  fields: ConnectionFields
  onChange: (patch: Partial<ConnectionFields>) => void
}) {
  const { t } = useTranslation()

  if (engine === 'sqlite') {
    return (
      <div className="sm:col-span-2">
        <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('databases.field.filePath')}</label>
        <input aria-label={t('databases.field.filePath')}
          value={fields.filePath}
          onChange={(e) => onChange({ filePath: e.target.value })}
          placeholder="./data/mydb.sqlite"
          className={inputClass}
        />
      </div>
    )
  }

  return (
    <>
      <div>
        <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('databases.field.host')}</label>
        <input aria-label={t('databases.field.host')} value={fields.host} onChange={(e) => onChange({ host: e.target.value })} placeholder="localhost" className={inputClass} />
      </div>
      <div>
        <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('databases.field.port')}</label>
        <input aria-label={t('databases.field.port')}
          value={fields.port}
          onChange={(e) => onChange({ port: e.target.value })}
          placeholder={DEFAULT_PORTS[engine]}
          className={inputClass}
        />
      </div>
      <div>
        <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('databases.field.username')}</label>
        <input aria-label={t('databases.field.username')} value={fields.username} onChange={(e) => onChange({ username: e.target.value })} className={inputClass} />
      </div>
      <div>
        <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('databases.field.password')}</label>
        <input aria-label={t('databases.field.password')} type="password" value={fields.password} onChange={(e) => onChange({ password: e.target.value })} className={inputClass} />
        <p className="mt-1 text-xs text-muted-foreground">{t('databases.field.passwordHint', { example: '${file:NAME}' })}</p>
      </div>

      {engine === 'oracle' ? (
        <>
          <div>
            <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('databases.field.oracleIdentifierType')}</label>
            <select aria-label={t('databases.field.oracleIdentifierType')}
              value={fields.oracleIdentifierType}
              onChange={(e) => onChange({ oracleIdentifierType: e.target.value as 'service_name' | 'sid' })}
              className={inputClass}
            >
              <option value="service_name">{t('databases.field.serviceName')}</option>
              <option value="sid">SID</option>
            </select>
          </div>
          <div>
            <label className="mb-1.5 block text-xs font-medium text-muted-foreground">
              {fields.oracleIdentifierType === 'sid' ? 'SID' : t('databases.field.serviceName')}
            </label>
            <input aria-label={fields.oracleIdentifierType === 'sid' ? 'SID' : t('databases.field.serviceName')} value={fields.database} onChange={(e) => onChange({ database: e.target.value })} placeholder="FREEPDB1" className={inputClass} />
          </div>
        </>
      ) : (
        <div>
          <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('databases.field.database')}</label>
          <input aria-label={t('databases.field.database')} value={fields.database} onChange={(e) => onChange({ database: e.target.value })} className={inputClass} />
        </div>
      )}

      {engine === 'postgres' && (
        <div>
          <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('databases.field.sslmode')}</label>
          <select aria-label={t('databases.field.sslmode')} value={fields.sslmode} onChange={(e) => onChange({ sslmode: e.target.value })} className={inputClass}>
            <option value="disable">disable</option>
            <option value="require">require</option>
            <option value="verify-ca">verify-ca</option>
            <option value="verify-full">verify-full</option>
          </select>
        </div>
      )}
      <div className="sm:col-span-2">
        <label className="mb-1.5 block text-xs font-medium text-muted-foreground">{t('databases.field.extra')}</label>
        <input aria-label={t('databases.field.extra')} value={fields.extra} onChange={(e) => onChange({ extra: e.target.value })} placeholder={EXTRA_EXAMPLE[engine]} className={inputClass} />
        <p className="mt-1 text-xs text-muted-foreground">{t('databases.field.extraHint')}</p>
      </div>
    </>
  )
}
