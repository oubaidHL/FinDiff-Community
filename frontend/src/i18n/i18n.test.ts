// SPDX-License-Identifier: AGPL-3.0-only

import { expect, it } from 'vitest'
import en from './en.json'
import fr from './fr.json'

const flat = (o: object, p = ''): Record<string, string> =>
  Object.entries(o).reduce((acc, [k, v]) => (v && typeof v === 'object' && !Array.isArray(v) ? { ...acc, ...flat(v, `${p}${k}.`) } : { ...acc, [p + k]: String(v) }), {})
const vars = (s: string) => [...new Set(s.match(/{{\w+/g) ?? [])].sort().join()

it('has the same texts and placeholders in both languages', () => {
  const a = flat(en)
  const b = flat(fr)
  expect(Object.keys(b).sort()).toEqual(Object.keys(a).sort())
  for (const k of Object.keys(a)) expect(`${k} ${vars(b[k])}`).toBe(`${k} ${vars(a[k])}`)
})
