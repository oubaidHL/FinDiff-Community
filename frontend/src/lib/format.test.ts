// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import { engineName, formatInterval, readableRowKey } from './format'

describe('formatInterval', () => {
  it('uses the largest unit that divides evenly', () => {
    expect(formatInterval(900, 'en')).toBe('15 minutes')
    expect(formatInterval(3600, 'en')).toBe('1 hour')
    expect(formatInterval(86400, 'fr')).toMatch(/^1\sjour$/)
    expect(formatInterval(90, 'en')).toBe('90 seconds')
    expect(formatInterval(0, 'en')).toBe('0 seconds')
  })
})

describe('readableRowKey', () => {
  it('shows the key values and hides the storage format', () => {
    expect(readableRowKey('pk:42\x1f')).toBe('42')
    expect(readableRowKey('pk:EUR\x1f2026\x1f')).toBe('EUR, 2026')
  })
  it('says nothing for rows without a primary key', () => {
    expect(readableRowKey('nopk:9f8a')).toBe('')
    expect(readableRowKey(undefined)).toBe('')
  })
})

it('names engines the way people do', () => {
  expect(engineName('mssql')).toBe('SQL Server')
  expect(engineName('something-new')).toBe('something-new')
})
