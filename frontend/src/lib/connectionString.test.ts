// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import { buildConnectionString, EMPTY_CONNECTION_FIELDS } from './connectionString'

const f = { ...EMPTY_CONNECTION_FIELDS, host: 'db', port: '1', database: 'app', username: 'u' }

describe('buildConnectionString', () => {
  it('keeps secret references as typed and encodes everything else', () => {
    expect(buildConnectionString('postgres', { ...f, password: '${file:db_pw}' })).toBe('postgres://u:${file:db_pw}@db:1/app?sslmode=disable')
    expect(buildConnectionString('oracle', { ...f, password: 'a@b${env:FINDIFF_SECRET_PW}' })).toBe('oracle://u:a%40b${env:FINDIFF_SECRET_PW}@db:1/app')
    expect(buildConnectionString('mssql', { ...f, password: '${other}' })).toBe('sqlserver://u:%24%7Bother%7D@db:1?database=app')
  })

  it('adds the extra options for every network engine', () => {
    expect(buildConnectionString('postgres', { ...f, sslmode: 'verify-full', extra: 'sslrootcert=/ca.pem' })).toBe('postgres://u:@db:1/app?sslmode=verify-full&sslrootcert=/ca.pem')
    expect(buildConnectionString('mysql', { ...f, extra: ' ?tls=true ' })).toBe('u:@tcp(db:1)/app?tls=true')
    expect(buildConnectionString('mssql', { ...f, extra: '&encrypt=true' })).toBe('sqlserver://u:@db:1?database=app&encrypt=true')
    expect(buildConnectionString('oracle', { ...f, extra: 'SSL=true' })).toBe('oracle://u:@db:1/app?SSL=true')
  })
})
