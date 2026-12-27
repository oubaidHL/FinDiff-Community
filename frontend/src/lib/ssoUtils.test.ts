// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import { knownSSOError, splitList } from '@/api/sso'

describe('splitList', () => {
  it('splits on commas, semicolons and newlines, trims and de-duplicates', () => {
    expect(splitList('corp.com, Corp.com;\n other.org ,,')).toEqual(['corp.com', 'other.org'])
  })
  it('returns nothing for blanks', () => {
    expect(splitList(' \n,; ')).toEqual([])
  })
})

describe('knownSSOError', () => {
  it('accepts only the fixed server codes, so arbitrary URL text is never displayed', () => {
    expect(knownSSOError('domain')).toBe('domain')
    expect(knownSSOError('<script>alert(1)</script>')).toBeNull()
    expect(knownSSOError('')).toBeNull()
    expect(knownSSOError(null)).toBeNull()
  })
})
