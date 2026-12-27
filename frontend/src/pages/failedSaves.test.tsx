// SPDX-License-Identifier: AGPL-3.0-only

import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import '@/i18n'
import { useAuth } from '@/hooks/useAuth'
import { admin, fakeApi, renderPage, settle, twoDatabases } from '@/test/fakeApi'
import SchemaManagerPage from './SchemaManagerPage'
import SettingsPage from './SettingsPage'

beforeEach(() => localStorage.clear())
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const column = '/table-mappings/m/column-mappings/price'

async function openTable() {
  const api = fakeApi({
    'GET /auth/me': admin,
    'GET /databases': twoDatabases,
    'GET /databases/prod/groups': [],
    'GET /databases/prod/metadata': [{ SchemaName: '', TableName: 'fees', Columns: [{ ColumnName: 'price' }] }],
    'GET /databases/prod/table-mappings': [{ id: 'm', raw_table_name: 'fees', business_label: '', category_position: '', description: '', is_monitored: true, is_ai_generated: false }],
    'GET /table-mappings/m/column-mappings': [],
    'PUT /databases/prod/table-mappings/fees': { id: 'm' },
  })
  renderPage(<SchemaManagerPage />)
  fireEvent.click(await screen.findByText('fees'))
  return api
}

describe('a column that could not be saved', () => {
  it('puts the box back', async () => {
    const api = await openTable()
    const box = (await screen.findByLabelText('Watch price')) as HTMLInputElement
    fireEvent.click(box)
    expect(box.checked).toBe(false)
    await waitFor(() => api.find('PUT', column))
    api.find('PUT', column).answer({ error: 'x' }, 500)
    await screen.findByText(/The column is as it was before/)
    expect(box.checked).toBe(true)
  })

  it('sends a label again with "Save Changes" before it says saved', async () => {
    const api = await openTable()
    const label = await screen.findByLabelText('Business label of price')
    fireEvent.change(label, { target: { value: 'Price' } })
    fireEvent.blur(label)
    await waitFor(() => api.find('PUT', column))
    const failed = api.find('PUT', column)
    failed.answer({ error: 'x' }, 500)
    await screen.findByText(/Your changes are still here/)
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() => expect(api.find('PUT', column)).not.toBe(failed))
    expect(screen.queryByText(/^Saved/)).toBeNull()
    expect(api.find('PUT', column).body).toEqual({ business_label: 'Price', is_monitored: true })
    api.find('PUT', column).answer({ id: 'c' })
    await screen.findByText(/^Saved/)
  })
})

describe('Settings', () => {
  it('cannot be saved after they failed to load: that would store the defaults', async () => {
    const settings = ['/settings/webhooks', '/settings/alert-rules', '/settings/retention', '/settings/ai', '/settings/sso']
    const api = fakeApi({ 'GET /auth/me': admin, 'GET /databases': [], 'GET /users': [] })
    renderPage(<SettingsPage />)
    await waitFor(() => settings.forEach((path) => api.find('GET', path)))
    await act(async () => {
      api.calls.filter((c) => settings.includes(c.path)).forEach((c) => c.answer({ error: 'x' }, 500))
      await settle()
    })
    const saves = screen.getAllByRole('button', { name: /^Save/ })
    expect(saves).toHaveLength(settings.length)
    saves.forEach((b) => expect(b).toBeDisabled())
    expect(screen.getByRole('button', { name: 'Delete old history now' })).toBeDisabled()
  })
})

describe('Sign out', () => {
  function Who() {
    const { user, logout } = useAuth()
    return <button onClick={() => logout().catch(() => {})}>{user ? 'signed in' : 'signed out'}</button>
  }
  it.each([
    [401, 'signed out'], // the session had already ended
    [500, 'signed in'], // the session may still be open: do not pretend otherwise
  ])('answer %i: %s', async (status, shown) => {
    const api = fakeApi({ 'GET /auth/me': admin })
    renderPage(<Who />)
    fireEvent.click(await screen.findByText('signed in'))
    await act(async () => {
      api.find('POST', '/auth/logout').answer({ error: 'x' }, status)
      await settle()
    })
    expect(screen.getByRole('button')).toHaveTextContent(shown)
  })
})
