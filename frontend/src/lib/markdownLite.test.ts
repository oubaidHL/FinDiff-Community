// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import { parseBlocks, parseInline } from './markdownLite'

describe('parseInline', () => {
  it('finds bold and code, keeps the rest as text', () => {
    expect(parseInline('Changed **rates** and `accounts` at 10:45')).toEqual([
      { type: 'text', text: 'Changed ' },
      { type: 'bold', text: 'rates' },
      { type: 'text', text: ' and ' },
      { type: 'code', text: 'accounts' },
      { type: 'text', text: ' at 10:45' },
    ])
  })
  it('keeps code inside bold so it can be rendered inside it', () => {
    expect(parseInline('**`rates`**')).toEqual([{ type: 'bold', text: '`rates`' }])
    expect(parseInline('`rates`')).toEqual([{ type: 'code', text: 'rates' }])
  })
  it('leaves unbalanced markers alone and never produces markup', () => {
    expect(parseInline('a ** b <script>x</script>')).toEqual([{ type: 'text', text: 'a ** b <script>x</script>' }])
  })
})

describe('parseBlocks', () => {
  it('groups consecutive list lines and keeps paragraphs', () => {
    const b = parseBlocks('Two things:\n- one\n- two\n\n1. first\n2) second\nDone.')
    expect(b).toEqual([
      { type: 'p', text: 'Two things:' },
      { type: 'ul', items: ['one', 'two'] },
      { type: 'ol', items: ['first', 'second'] },
      { type: 'p', text: 'Done.' },
    ])
  })
  it('ignores blank text', () => {
    expect(parseBlocks('  \n ')).toEqual([])
  })
})
