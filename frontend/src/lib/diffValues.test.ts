// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import { diffFields, parseValues, hasRowHistory } from './diffValues'

describe('parseValues', () => {
  it('parses a JSON object', () => expect(parseValues('{"a":"1"}')).toEqual({ a: '1' }))
  it('returns {} for empty or malformed input instead of throwing', () => {
    expect(parseValues('')).toEqual({})
    expect(parseValues('{oops')).toEqual({})
  })
})

describe('diffFields', () => {
  it('reports only changed keys', () => {
    expect(diffFields({ a: '1', b: '2' }, { a: '1', b: '3' })).toEqual([{ key: 'b', oldValue: '2', newValue: '3' }])
  })
  it('marks added and removed keys with a dash', () => {
    const out = diffFields({ gone: 'x' }, { added: 'y' })
    expect(out).toContainEqual({ key: 'gone', oldValue: 'x', newValue: '—' })
    expect(out).toContainEqual({ key: 'added', oldValue: '—', newValue: 'y' })
  })
  it('returns nothing when identical', () => expect(diffFields({ a: '1' }, { a: '1' })).toEqual([]))
})

describe('hasRowHistory', () => {
  it('is false for a row that is only known by its content', () => {
    expect(hasRowHistory({ RowPrimaryKey: 'nopk:3fa9' })).toBe(false)
    expect(hasRowHistory({ RowPrimaryKey: 'pk:1\x1f' })).toBe(true)
  })
})
