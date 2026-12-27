// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from 'react'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import '@/i18n'
import ConfirmDialog from './ConfirmDialog'
import ListInput from './ListInput'
import Modal from './Modal'

afterEach(cleanup)

describe('ListInput', () => {
  function Harness({ onList }: { onList: (l: string[]) => void }) {
    const [list, setList] = useState<string[]>([])
    return <ListInput aria-label="to" value={list} onChange={(l) => { setList(l); onList(l) }} />
  }
  it('keeps the comma while typing a second value', () => {
    const onList = vi.fn()
    render(<Harness onList={onList} />)
    const input = screen.getByLabelText('to') as HTMLInputElement
    fireEvent.change(input, { target: { value: 'a@example.com,' } })
    expect(input.value).toBe('a@example.com,')
    fireEvent.change(input, { target: { value: 'a@example.com, b@example.com' } })
    expect(input.value).toBe('a@example.com, b@example.com')
    expect(onList).toHaveBeenLastCalledWith(['a@example.com', 'b@example.com'])
  })
})

describe('dialogs', () => {
  it('starts a confirmation on Cancel, and Esc closes only the top dialog', () => {
    const closeOuter = vi.fn()
    const cancel = vi.fn()
    const page = (asking: boolean) => (
      <Modal open onClose={closeOuter} title="Outer">
        <ConfirmDialog open={asking} title="Sure?" message="Really" danger onConfirm={() => {}} onCancel={cancel} />
      </Modal>
    )
    const { rerender } = render(page(false))
    rerender(page(true))
    expect(document.activeElement?.textContent).toBe('Cancel')
    fireEvent.keyDown(window, { key: 'Escape' })
    expect(cancel).toHaveBeenCalledTimes(1)
    expect(closeOuter).not.toHaveBeenCalled()
  })
})
