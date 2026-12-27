// SPDX-License-Identifier: AGPL-3.0-only

import { Fragment } from 'react'
import CodeBlock from '@/components/ui/CodeBlock'
import { parseBlocks, parseInline } from '@/lib/markdownLite'

interface Segment {
  type: 'text' | 'code'
  content: string
  language?: string
}

// Splits on fenced code blocks (```lang\n...\n```) so anything the model
// marks as code/a command renders in its own block with a copy button,
// instead of blending into the surrounding prose as plain text.
function parseSegments(text: string): Segment[] {
  const fence = /```(\w+)?\n([\s\S]*?)```/g
  const segments: Segment[] = []
  let lastIndex = 0
  let match: RegExpExecArray | null

  while ((match = fence.exec(text)) !== null) {
    if (match.index > lastIndex) {
      segments.push({ type: 'text', content: text.slice(lastIndex, match.index) })
    }
    segments.push({ type: 'code', content: match[2].replace(/\n$/, ''), language: match[1] })
    lastIndex = fence.lastIndex
  }
  if (lastIndex < text.length) {
    segments.push({ type: 'text', content: text.slice(lastIndex) })
  }
  return segments
}

function Inline({ text }: { text: string }) {
  return (
    <>
      {parseInline(text).map((t, i) =>
        t.type === 'bold' ? (
          <strong key={i} className="font-semibold">
            <Inline text={t.text} />
          </strong>
        ) : t.type === 'code' ? (
          <code key={i} className="rounded bg-background/70 px-1 py-0.5 font-mono text-[0.85em]">
            {t.text}
          </code>
        ) : (
          <Fragment key={i}>{t.text}</Fragment>
        ),
      )}
    </>
  )
}

function Prose({ text }: { text: string }) {
  return (
    <>
      {parseBlocks(text).map((b, i) =>
        b.type === 'p' ? (
          <p key={i} className="whitespace-pre-wrap">
            <Inline text={b.text} />
          </p>
        ) : (
          (b.type === 'ul' ? (
            <ul key={i} className="list-disc space-y-1 pl-5">
              {b.items.map((it, j) => (
                <li key={j}>
                  <Inline text={it} />
                </li>
              ))}
            </ul>
          ) : (
            <ol key={i} className="list-decimal space-y-1 pl-5">
              {b.items.map((it, j) => (
                <li key={j}>
                  <Inline text={it} />
                </li>
              ))}
            </ol>
          ))
        ),
      )}
    </>
  )
}

export default function MessageContent({ text }: { text: string }) {
  const segments = parseSegments(text)
  return (
    <div className="space-y-2">
      {segments.map((seg, i) =>
        seg.type === 'code' ? (
          <CodeBlock key={i} code={seg.content} language={seg.language} />
        ) : (
          seg.content.trim() && <Prose key={i} text={seg.content} />
        ),
      )}
    </div>
  )
}

