// SPDX-License-Identifier: AGPL-3.0-only

import { afterEach, describe, expect, it, vi } from 'vitest'
import { copyText } from './clipboard'
import { newId } from './id'

// http://server:8080 is not a "secure context": crypto.randomUUID and
// navigator.clipboard do not exist there, and buttons using them went dead.
describe('on a plain http address', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('still makes unique, valid ids', () => {
    vi.stubGlobal('crypto', { getRandomValues: globalThis.crypto.getRandomValues.bind(globalThis.crypto) })
    const a = newId()
    expect(a).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
    expect(newId()).not.toBe(a)
  })

  it('still copies, and says when it could not', async () => {
    const exec = vi.fn(() => true)
    document.execCommand = exec
    expect(await copyText('hello')).toBe(true)
    expect(exec).toHaveBeenCalledWith('copy')
    expect(document.querySelector('textarea')).toBeNull()
    exec.mockReturnValue(false)
    expect(await copyText('hello')).toBe(false)
  })
})
