// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import { parseRecipients } from '@/api/reports'

describe('parseRecipients', () => {
  it('splits on commas, semicolons and whitespace, trims and de-duplicates', () => {
    expect(parseRecipients('a@x.com, B@y.com;c@z.com\n a@X.com ')).toEqual(['a@x.com', 'B@y.com', 'c@z.com'])
  })
  it('returns nothing for blank input', () => {
    expect(parseRecipients('  ,; \n')).toEqual([])
  })
})
