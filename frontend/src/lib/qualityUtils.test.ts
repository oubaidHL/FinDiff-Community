// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import { parseBound } from '@/api/quality'

describe('parseBound', () => {
  it('treats blank as unbounded and numbers as numbers', () => {
    expect(parseBound('')).toBeNull()
    expect(parseBound('  ')).toBeNull()
    expect(parseBound('0')).toBe(0)
    expect(parseBound('-12.5')).toBe(-12.5)
    expect(parseBound('1e3')).toBe(1000)
  })
  it('flags text, NaN and infinity as invalid', () => {
    expect(parseBound('abc')).toBeUndefined()
    expect(parseBound('Infinity')).toBeUndefined()
    expect(parseBound('NaN')).toBeUndefined()
  })
})
