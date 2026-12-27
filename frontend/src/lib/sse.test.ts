// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from 'vitest'
import { SSEParser } from './sse'

const ev = (event: string, data: string) => `event: ${event}\ndata: ${data}\n\n`

describe('SSEParser', () => {
  it('parses a single event', () => {
    expect(new SSEParser().push(ev('delta', '{"text":"hi"}'))).toEqual([{ event: 'delta', data: '{"text":"hi"}' }])
  })

  it('parses several events delivered in one chunk, in order', () => {
    const out = new SSEParser().push(ev('delta', 'a') + ev('delta', 'b') + ev('done', 'c'))
    expect(out.map((e) => e.data)).toEqual(['a', 'b', 'c'])
    expect(out[2].event).toBe('done')
  })

  it('does not emit an event until its blank line arrives', () => {
    const p = new SSEParser()
    expect(p.push('event: delta\ndata: partial')).toEqual([])
    expect(p.push('\n')).toEqual([]) // single newline: still inside the event
    expect(p.push('\n')).toEqual([{ event: 'delta', data: 'partial' }])
  })

  it('reassembles an event split at every possible byte boundary', () => {
    const whole = ev('delta', '{"text":"héllo wörld"}') + ev('done', '{"answer":"x"}')
    for (let i = 1; i < whole.length; i++) {
      const p = new SSEParser()
      const got = [...p.push(whole.slice(0, i)), ...p.push(whole.slice(i))]
      expect(got.map((e) => e.event)).toEqual(['delta', 'done'])
      expect(got[0].data).toBe('{"text":"héllo wörld"}')
    }
  })

  it('copes with CRLF line endings, including a CRLF pair split across chunks', () => {
    const p = new SSEParser()
    const crlf = 'event: delta\r\ndata: x\r\n\r\n'
    expect(p.push(crlf)).toEqual([{ event: 'delta', data: 'x' }])
    const q = new SSEParser()
    expect([...q.push('event: delta\r\ndata: y\r'), ...q.push('\n\r\n')]).toEqual([{ event: 'delta', data: 'y' }])
  })

  it('ignores comment/keep-alive lines and joins multi-line data', () => {
    const out = new SSEParser().push(': keep-alive\n\nevent: delta\ndata: line1\ndata: line2\n\n')
    expect(out).toEqual([{ event: 'delta', data: 'line1\nline2' }])
  })

  it('uses "message" as the default event name and tolerates a missing space after the colon', () => {
    expect(new SSEParser().push('data:nospace\n\n')).toEqual([{ event: 'message', data: 'nospace' }])
  })

  it('never emits a block that has no data', () => {
    expect(new SSEParser().push('event: ping\n\n')).toEqual([])
  })
})
