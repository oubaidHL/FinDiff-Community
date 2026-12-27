// SPDX-License-Identifier: AGPL-3.0-only

import { act, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { describe, expect, it } from 'vitest'
import { useUrlFilters } from './useUrlFilters'

const EMPTY = { changeType: '', tableName: '' }

function setup(initialUrl: string) {
  const wrapper = ({ children }: { children: ReactNode }) => <MemoryRouter initialEntries={[initialUrl]}>{children}</MemoryRouter>
  // Read the filters and the live URL from the same render so we can assert on both.
  return renderHook(
    () => {
      const [filters, update] = useUrlFilters(EMPTY)
      return { filters, update, search: useLocation().search }
    },
    { wrapper },
  )
}

describe('useUrlFilters', () => {
  it('reads initial values from the URL and defaults the rest to empty', () => {
    const { result } = setup('/x?changeType=UPDATE')
    expect(result.current.filters).toEqual({ changeType: 'UPDATE', tableName: '' })
  })

  it('writes updates to the URL', () => {
    const { result } = setup('/x')
    act(() => result.current.update({ tableName: 'TBL_LOANS' }))
    expect(result.current.filters.tableName).toBe('TBL_LOANS')
    expect(result.current.search).toBe('?tableName=TBL_LOANS')
  })

  it('removes a key from the URL when it is cleared to empty', () => {
    const { result } = setup('/x?changeType=UPDATE&tableName=T')
    act(() => result.current.update({ changeType: '' }))
    expect(result.current.search).toBe('?tableName=T')
    expect(result.current.filters.changeType).toBe('')
  })

  it('clears everything with the empty filter object (the "Clear" button)', () => {
    const { result } = setup('/x?changeType=UPDATE&tableName=T')
    act(() => result.current.update(EMPTY))
    expect(result.current.search).toBe('')
  })

  it('leaves unrelated query params alone (e.g. the Timeline db param)', () => {
    const { result } = setup('/x?db=abc')
    act(() => result.current.update({ tableName: 'T' }))
    expect(new URLSearchParams(result.current.search).get('db')).toBe('abc')
  })
})
