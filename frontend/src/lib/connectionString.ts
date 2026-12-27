// SPDX-License-Identifier: AGPL-3.0-only

export type Engine = 'postgres' | 'mysql' | 'mariadb' | 'mssql' | 'oracle' | 'sqlite'

export interface ConnectionFields {
  host: string
  port: string
  database: string
  username: string
  password: string
  oracleIdentifierType: 'service_name' | 'sid'
  sslmode: string
  filePath: string
  extra: string // driver options, e.g. TLS: key=value&key=value
}

export const EMPTY_CONNECTION_FIELDS: ConnectionFields = {
  host: '',
  port: '',
  database: '',
  username: '',
  password: '',
  oracleIdentifierType: 'service_name',
  sslmode: 'disable',
  filePath: '',
  extra: '',
}

// One example per engine for the "extra options" field, all about TLS because that is what it is mostly for.
export const EXTRA_EXAMPLE: Partial<Record<Engine, string>> = {
  postgres: 'sslrootcert=/certs/ca.pem',
  mysql: 'tls=true',
  mariadb: 'tls=true',
  mssql: 'encrypt=true',
  oracle: 'SSL=true',
}

export const DEFAULT_PORTS: Partial<Record<Engine, string>> = {
  postgres: '5432',
  mysql: '3306',
  mariadb: '3306',
  mssql: '1433',
  oracle: '1521',
}

// Whether a set of structured fields has enough filled in to attempt
// building a connection string — used to gate the submit button and to
// decide whether an edit form's "leave connection unchanged" default
// should kick in instead.
export function hasConnectionInput(engine: Engine, f: ConnectionFields): boolean {
  if (engine === 'sqlite') return f.filePath.trim() !== ''
  return f.host.trim() !== '' || f.database.trim() !== '' || f.username.trim() !== ''
}

// Builds each engine's own DSN shape from structured fields. Postgres,
// MSSQL, and Oracle DSNs are real URLs, so credentials are percent-encoded
// (a literal "@" or ":" in a password would otherwise break parsing).
// MySQL/MariaDB's DSN ("user:pass@tcp(host:port)/db") is a driver-specific
// format, not a URL — it doesn't decode percent-escapes, so those are left
// as typed; a password with ":" or "@" genuinely won't work with that
// driver's DSN syntax, which is a real limitation of the format itself,
// not something this builder can paper over.
export function buildConnectionString(engine: Engine, f: ConnectionFields): string {
  if (engine === 'sqlite') return f.filePath
  const base = baseConnectionString(engine, f)
  const extra = f.extra.trim().replace(/^[?&]+/, '')
  if (!extra) return base
  return `${base}${base.includes('?') ? '&' : '?'}${extra}`
}

// Percent-encodes everything except secret references (${file:NAME}, ${env:NAME}): the server
// only recognises them as typed.
function enc(value: string): string {
  return value
    .split(/(\$\{(?:env|file):[^}]*\})/)
    .map((part, i) => (i % 2 === 1 ? part : encodeURIComponent(part)))
    .join('')
}

function baseConnectionString(engine: Exclude<Engine, 'sqlite'>, f: ConnectionFields): string {
  switch (engine) {
    case 'postgres': {
      const qs = f.sslmode ? `?sslmode=${f.sslmode}` : ''
      return `postgres://${enc(f.username)}:${enc(f.password)}@${f.host}:${f.port}/${f.database}${qs}`
    }
    case 'mysql':
    case 'mariadb':
      return `${f.username}:${f.password}@tcp(${f.host}:${f.port})/${f.database}`
    case 'mssql':
      return `sqlserver://${enc(f.username)}:${enc(f.password)}@${f.host}:${f.port}?database=${f.database}`
    case 'oracle':
      return f.oracleIdentifierType === 'sid'
        ? `oracle://${enc(f.username)}:${enc(f.password)}@${f.host}:${f.port}?SID=${f.database}`
        : `oracle://${enc(f.username)}:${enc(f.password)}@${f.host}:${f.port}/${f.database}`
  }
}
