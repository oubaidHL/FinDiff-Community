// SPDX-License-Identifier: AGPL-3.0-only

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import '@/i18n'
import CopilotDrawer from './CopilotDrawer'

const conversation = (id: string) => ({ id, title: `chat ${id}`, created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z' })
const saved = (id: string, content: string, role = 'user') => ({ id: content, conversation_id: id, role, content, created_at: '2026-01-01T00:00:00Z' })

// A server whose answers to questions, and to the opening of conversations in `held`, wait for the test.
let messages: Record<string, unknown[]>
let streams: Record<string, { piece: (text: string) => Promise<void>; done: (answer: string) => Promise<void>; fail: (error: string) => Promise<void> }>
let held: Record<string, () => void>
let created: (() => void) | null

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200 })

beforeEach(() => {
  messages = { a: [saved('a', 'old question a')], b: [saved('b', 'old question b')] }
  streams = {}
  held = {}
  created = null
  Element.prototype.scrollTo = () => undefined
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    const [, id, what] = /conversations(?:\/([^/?]+))?(?:\/(\w+))?/.exec(url) ?? []
    if (!id && init?.method === 'POST') {
      return new Promise<Response>((resolve) => {
        created = () => {
          messages.new = []
          resolve(json({ id: 'new' }))
        }
      })
    }
    if (!id) return json([conversation('a'), conversation('b')])
    if (what !== 'messages') {
      const body = { ...conversation(id), messages: [...messages[id]], attachments: [] }
      if (id in held) await new Promise<void>((resolve) => (held[id] = resolve))
      return json(body)
    }
    messages[id].push(saved(id, JSON.parse(String(init?.body)).question))
    const encoder = new TextEncoder()
    return new Response(
      new ReadableStream({
        start(controller) {
          const send = (event: string, data: unknown) =>
            act(async () => {
              controller.enqueue(encoder.encode(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`))
              if (event !== 'delta') controller.close()
              await new Promise((r) => setTimeout(r, 10))
            })
          streams[id] = {
            piece: (text) => send('delta', { text }),
            done: (answer) => {
              messages[id].push(saved(id, answer, 'assistant'))
              return send('done', { message_id: answer, answer })
            },
            fail: (error) => send('error', { error }),
          }
        },
      }),
      { status: 200, headers: { 'Content-Type': 'text/event-stream' } },
    )
  })
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

async function openDrawer() {
  render(<CopilotDrawer open onClose={() => undefined} />)
  await screen.findByText('old question a')
  fireEvent.click(screen.getByLabelText('History'))
}
const openChat = (id: string) => fireEvent.click(screen.getByText(`chat ${id}`))
const history = () => fireEvent.click(screen.getByLabelText('History'))
function ask(question: string) {
  fireEvent.change(screen.getByLabelText(/ask/i), { target: { value: question } })
  fireEvent.click(screen.getByLabelText('Send'))
}

describe('an answer that is still being written', () => {
  it('stays in its own conversation', async () => {
    await openDrawer()
    ask('why a?')
    await waitFor(() => expect(streams.a).toBeDefined())
    await streams.a.piece('half of ')
    expect(screen.getByText('half of')).toBeTruthy()

    openChat('b')
    await screen.findByText('old question b')
    expect(screen.queryByText('half of')).toBeNull()

    // The other conversation can be used meanwhile.
    ask('why b?')
    await waitFor(() => expect(streams.b).toBeDefined())
    await streams.a.done('answer for a')
    expect(screen.queryByText('answer for a')).toBeNull()
    await streams.b.done('answer for b')
    expect(screen.getByText('answer for b')).toBeTruthy()

    history()
    openChat('a')
    expect(await screen.findByText('answer for a')).toBeTruthy()
    expect(screen.queryByText('answer for b')).toBeNull()
  })

  it('goes on when its conversation is opened again', async () => {
    await openDrawer()
    ask('why a?')
    await waitFor(() => expect(streams.a).toBeDefined())
    openChat('b')
    await screen.findByText('old question b')
    await streams.a.piece('half of ')
    history()
    openChat('a')
    expect(await screen.findByText('half of')).toBeTruthy()
    await streams.a.done('answer for a')
    expect(screen.getAllByText('answer for a')).toHaveLength(1)
  })

  it('is shown once when the saved conversation already had it', async () => {
    await openDrawer()
    ask('why a?')
    await waitFor(() => expect(streams.a).toBeDefined())
    messages.a.push(saved('a', 'answer for a', 'assistant')) // saved, but the last event is still on its way
    openChat('a')
    await screen.findByText('answer for a')
    await streams.a.done('answer for a')
    expect(screen.getAllByText('answer for a')).toHaveLength(1)
  })

  it('is not lost when it ends while its conversation is being opened again', async () => {
    await openDrawer()
    ask('why a?')
    await waitFor(() => expect(streams.a).toBeDefined())
    openChat('b')
    await screen.findByText('old question b')
    held.a = () => undefined
    history()
    openChat('a')
    await waitFor(() => expect(held.a.length).toBe(1))
    const release = held.a
    delete held.a
    await streams.a.done('answer for a')
    await act(async () => release())
    expect(await screen.findByText('answer for a')).toBeTruthy()
  })

  it('shows its error in its own conversation only', async () => {
    await openDrawer()
    ask('why a?')
    await waitFor(() => expect(streams.a).toBeDefined())
    openChat('b')
    await screen.findByText('old question b')
    await streams.a.fail('the model is gone')
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('does not bring back a new conversation the user has left', async () => {
    await openDrawer()
    fireEvent.click(screen.getByLabelText('New conversation'))
    ask('why new?')
    await waitFor(() => expect(created).not.toBeNull())
    history()
    openChat('b')
    await screen.findByText('old question b')
    await act(async () => created!())
    await waitFor(() => expect(streams.new).toBeDefined())
    await streams.new.done('answer for new')
    expect(screen.getByText('old question b')).toBeTruthy()
    expect(screen.queryByText('answer for new')).toBeNull()
  })
})

it('shows the conversation that was opened last, whatever answers first', async () => {
  await openDrawer()
  held.b = () => undefined
  openChat('b')
  await waitFor(() => expect(held.b.length).toBe(1))
  fireEvent.click(screen.getByLabelText('New conversation'))
  await act(async () => held.b())
  await act(() => new Promise((r) => setTimeout(r, 10)))
  expect(screen.queryByText('old question b')).toBeNull()
})
