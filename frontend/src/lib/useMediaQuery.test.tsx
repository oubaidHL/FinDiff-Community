// SPDX-License-Identifier: AGPL-3.0-only

import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { useMediaQuery } from './useMediaQuery'

// A controllable matchMedia: `width` is the fake viewport; tests can resize it
// with or without the browser dispatching the MediaQueryList change event.
function installMatchMedia(initialWidth: number) {
  const state = { width: initialWidth }
  const listeners = new Set<() => void>()
  window.matchMedia = ((query: string) => {
    const min = Number(/min-width:\s*(\d+)px/.exec(query)?.[1] ?? 0)
    return {
      get matches() {
        return state.width >= min
      },
      media: query,
      addEventListener: (_: string, fn: () => void) => listeners.add(fn),
      removeEventListener: (_: string, fn: () => void) => listeners.delete(fn),
    } as unknown as MediaQueryList
  }) as typeof window.matchMedia
  return { state, fireChange: () => listeners.forEach((fn) => fn()) }
}

describe('useMediaQuery', () => {
  const original = window.matchMedia
  beforeEach(() => void 0)
  afterEach(() => {
    window.matchMedia = original
  })

  it('reports the initial state', () => {
    installMatchMedia(1280)
    expect(renderHook(() => useMediaQuery('(min-width: 768px)')).result.current).toBe(true)
    installMatchMedia(375)
    expect(renderHook(() => useMediaQuery('(min-width: 768px)')).result.current).toBe(false)
  })

  it('follows the MediaQueryList change event', () => {
    const mm = installMatchMedia(1280)
    const { result } = renderHook(() => useMediaQuery('(min-width: 768px)'))
    act(() => {
      mm.state.width = 375
      mm.fireChange()
    })
    expect(result.current).toBe(false)
  })

  it('also follows a plain window resize when no change event is dispatched', () => {
    const mm = installMatchMedia(1280)
    const { result } = renderHook(() => useMediaQuery('(min-width: 768px)'))
    expect(result.current).toBe(true)
    act(() => {
      mm.state.width = 375 // resized, but the environment never fires `change`
      window.dispatchEvent(new Event('resize'))
    })
    expect(result.current).toBe(false)
    act(() => {
      mm.state.width = 1024
      window.dispatchEvent(new Event('resize'))
    })
    expect(result.current).toBe(true)
  })

  it('stops listening after unmount', () => {
    const mm = installMatchMedia(1280)
    const { result, unmount } = renderHook(() => useMediaQuery('(min-width: 768px)'))
    unmount()
    mm.state.width = 375
    window.dispatchEvent(new Event('resize'))
    expect(result.current).toBe(true) // frozen at its last value, no update after unmount
  })
})
