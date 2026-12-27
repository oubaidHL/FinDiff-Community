// SPDX-License-Identifier: AGPL-3.0-only

export interface SSEEvent {
  event: string
  data: string
}

// Incremental Server-Sent Events parser. Network reads split the stream at
// arbitrary byte boundaries — mid-line, mid-event, even between the two
// newlines that end an event — so input is buffered and an event is emitted
// only once its terminating blank line has arrived.
//
// Handles LF and CRLF line endings, `:` comment lines, multi-line `data:`
// fields (joined with "\n") and the default event name "message". A lone CR
// as a line ending is not supported (FinDiff's own server only sends LF).
export class SSEParser {
  private buf = ''

  push(chunk: string): SSEEvent[] {
    this.buf += chunk
    const out: SSEEvent[] = []
    const boundary = /\r?\n\r?\n/
    for (;;) {
      const m = boundary.exec(this.buf)
      if (!m) break
      const block = this.buf.slice(0, m.index)
      this.buf = this.buf.slice(m.index + m[0].length)
      const ev = parseBlock(block)
      if (ev) out.push(ev)
    }
    return out
  }
}

function parseBlock(block: string): SSEEvent | null {
  let event = 'message'
  const data: string[] = []
  for (const line of block.split(/\r?\n/)) {
    if (line === '' || line.startsWith(':')) continue
    const colon = line.indexOf(':')
    const field = colon === -1 ? line : line.slice(0, colon)
    let value = colon === -1 ? '' : line.slice(colon + 1)
    if (value.startsWith(' ')) value = value.slice(1)
    if (field === 'event') event = value
    else if (field === 'data') data.push(value)
  }
  return data.length === 0 ? null : { event, data: data.join('\n') }
}
