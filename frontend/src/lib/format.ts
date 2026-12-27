// SPDX-License-Identifier: AGPL-3.0-only

import type { Engine } from './connectionString'

// 900 -> "15 minutes", 86400 -> "1 day": the largest unit that divides evenly.
export function formatInterval(seconds: number, lang: string): string {
  const [size, unit] = ([[86400, 'day'], [3600, 'hour'], [60, 'minute'], [1, 'second']] as const).find(([s]) => seconds >= s && seconds % s === 0) ?? [1, 'second']
  return new Intl.NumberFormat(lang, { style: 'unit', unit, unitDisplay: 'long' }).format(seconds / size)
}

const ENGINE_NAMES: Record<Engine, string> = {
  postgres: 'PostgreSQL',
  mysql: 'MySQL',
  mariadb: 'MariaDB',
  mssql: 'SQL Server',
  oracle: 'Oracle',
  sqlite: 'SQLite',
}

export function engineName(engine: string): string {
  return ENGINE_NAMES[engine as Engine] ?? engine
}

// Row keys are stored as "pk:" plus each key value followed by a \x1f separator.
// Rows without a primary key carry a hash instead, which tells a reader nothing.
export function readableRowKey(key: string | undefined): string {
  return key?.startsWith('pk:') ? key.slice(3).split('\x1f').filter(Boolean).join(', ') : ''
}
