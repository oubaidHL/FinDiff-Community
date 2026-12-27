// SPDX-License-Identifier: AGPL-3.0-only

// A deliberately small subset of Markdown for AI answers: paragraphs, bullet and numbered lists,
// **bold** and `inline code`. Everything becomes React nodes (never raw HTML), so a model cannot inject markup.

export type Block = { type: 'p'; text: string } | { type: 'ul' | 'ol'; items: string[] }
export type Inline = { type: 'text' | 'bold' | 'code'; text: string }

const BULLET = /^\s*[-*•]\s+(.*)$/
const NUMBERED = /^\s*\d+[.)]\s+(.*)$/

export function parseBlocks(text: string): Block[] {
  const blocks: Block[] = []
  let para: string[] = []
  const flush = () => {
    const t = para.join('\n').trim()
    if (t) blocks.push({ type: 'p', text: t })
    para = []
  }
  for (const line of text.split('\n')) {
    const b = BULLET.exec(line)
    const n = NUMBERED.exec(line)
    const kind = b ? 'ul' : n ? 'ol' : null
    if (!kind) {
      para.push(line)
      continue
    }
    flush()
    const last = blocks[blocks.length - 1]
    const item = (b ?? n)![1]
    if (last && last.type === kind) last.items.push(item)
    else blocks.push({ type: kind, items: [item] })
  }
  flush()
  return blocks
}

export function parseInline(text: string): Inline[] {
  const out: Inline[] = []
  const re = /(\*\*[^*\n]+\*\*|`[^`\n]+`)/g
  let last = 0
  let m: RegExpExecArray | null
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) out.push({ type: 'text', text: text.slice(last, m.index) })
    const tok = m[0]
    out.push(tok.startsWith('**') ? { type: 'bold', text: tok.slice(2, -2) } : { type: 'code', text: tok.slice(1, -1) })
    last = re.lastIndex
  }
  if (last < text.length) out.push({ type: 'text', text: text.slice(last) })
  return out
}
