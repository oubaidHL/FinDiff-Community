// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from 'react'
import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import '@/i18n'
import AnonymizePanel from '@/components/dumps/AnonymizePanel'
import { admin, fakeApi, renderPage, settle, twoDatabases, type Call } from '@/test/fakeApi'
import AuditLogPage from './AuditLogPage'
import DashboardPage from './DashboardPage'
import DataIntegrityPage from './DataIntegrityPage'
import DiffTimelinePage from './DiffTimelinePage'
import SchemaManagerPage from './SchemaManagerPage'
import SystemHealthPage from './SystemHealthPage'

// The user chooses something, then something else before the first answer is
// there. The first answer arrives last and must not land on the second choice.

const base = { 'GET /auth/me': admin, 'GET /databases': twoDatabases, 'GET /users/assignable': [] }

beforeEach(() => {
  localStorage.clear()
  vi.stubGlobal('WebSocket', class { close() {} })
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

async function answer(call: Call, body: unknown, status?: number) {
  await act(async () => {
    call.answer(body, status)
    await settle()
  })
}
const chooseDatabase = (id: string) => fireEvent.change(screen.getByDisplayValue('prod'), { target: { value: id } })
const table = (name: string) => ({ SchemaName: '', TableName: name, Columns: [{ SchemaName: '', TableName: name, ColumnName: 'price', DataType: 'real' }] })
const mapping = (db: string) => ({ id: `${db}-mapping`, raw_table_name: 'fees', business_label: `${db} label`, category_position: '', description: '', is_monitored: true, is_ai_generated: false })

describe('Schema Manager', () => {
  async function switchToStaging(routes = {}) {
    const api = fakeApi({ ...base, 'GET /databases/prod/groups': [], 'GET /databases/staging/groups': [], ...routes })
    renderPage(<SchemaManagerPage />)
    await waitFor(() => api.find('GET', '/databases/prod/table-mappings'))
    chooseDatabase('staging')
    await waitFor(() => api.find('GET', '/databases/staging/metadata'))
    return api
  }

  it('saves a column on the database on screen, whatever the order of the answers', async () => {
    const api = await switchToStaging({ 'GET /table-mappings/staging-mapping/column-mappings': [], 'GET /table-mappings/prod-mapping/column-mappings': [] })
    await answer(api.find('GET', '/databases/staging/metadata'), [table('fees')])
    // Without its saved settings a table cannot be opened: saving would overwrite them.
    expect(screen.queryByText('fees')).toBeNull()
    await answer(api.find('GET', '/databases/staging/table-mappings'), [mapping('staging')])
    await answer(api.find('GET', '/databases/prod/table-mappings'), [mapping('prod')])

    expect(screen.queryByText('prod label')).toBeNull()
    fireEvent.click(screen.getByText('staging label'))
    fireEvent.click(await screen.findByLabelText('Watch price'))
    await waitFor(() => api.find('PUT', '/table-mappings/staging-mapping/column-mappings/price'))
    expect(api.calls.some((c) => c.path.includes('prod-mapping'))).toBe(false)
  })

  it('does not keep the settings of the first database after a switch', async () => {
    const api = fakeApi({ ...base, 'GET /databases/prod/groups': [], 'GET /databases/staging/groups': [], 'GET /databases/prod/table-mappings': [mapping('prod')], 'GET /databases/prod/metadata': [table('fees')], 'GET /databases/staging/metadata': [table('fees')] })
    renderPage(<SchemaManagerPage />)
    await screen.findByText('prod label')
    chooseDatabase('staging')
    await act(settle)
    expect(screen.queryByText('fees')).toBeNull()
    await answer(api.find('GET', '/databases/staging/table-mappings'), { error: 'x' }, 500)
    expect(screen.queryByText('fees')).toBeNull()
    expect(screen.getByRole('alert')).toBeInTheDocument()
  })

  it('waits for the settings again after going there and back', async () => {
    const api = fakeApi({ ...base, 'GET /databases/prod/groups': [], 'GET /databases/staging/groups': [], 'GET /databases/prod/metadata': [table('fees')] })
    renderPage(<SchemaManagerPage />)
    await waitFor(() => api.find('GET', '/databases/prod/table-mappings'))
    await answer(api.find('GET', '/databases/prod/table-mappings'), [mapping('prod')])
    chooseDatabase('staging')
    fireEvent.change(screen.getByDisplayValue('staging'), { target: { value: 'prod' } })
    await act(settle)
    expect(screen.queryByText('fees')).toBeNull() // its label is not here yet: saving now would wipe it
    await answer(api.find('GET', '/databases/prod/table-mappings'), [mapping('prod')])
    expect(screen.getByText('prod label')).toBeInTheDocument()
  })

  it('ignores the groups and the table list of the first database', async () => {
    const api = fakeApi({ ...base, 'GET /databases/staging/groups': [], 'GET /databases/staging/table-mappings': [], 'GET /databases/staging/metadata': [table('fees')] })
    renderPage(<SchemaManagerPage />)
    await waitFor(() => api.find('GET', '/databases/prod/metadata'))
    chooseDatabase('staging')
    await screen.findByText('fees')
    await answer(api.find('GET', '/databases/prod/groups'), [{ id: 'g', name: 'prod group', description: '' }])
    await answer(api.find('GET', '/databases/prod/metadata'), [table('only_in_prod')])
    expect(screen.queryByText('prod group')).toBeNull()
    expect(screen.queryByText('only_in_prod')).toBeNull()
    expect(screen.getByText('fees')).toBeInTheDocument()
  })
})

describe('Diff Timeline', () => {
  const event = (db: string) => ({ ID: db, DatabaseID: db, TableName: `${db}_table`, CategoryPosition: '', ChangeType: 'INSERT', RowPrimaryKey: '1', OldValuesJSON: '', NewValuesJSON: '{"a":1}', DetectedAt: '2026-01-01T00:00:00Z', Expected: false, ExpectedChangeID: '' })

  it('shows the changes of the database on screen', async () => {
    const api = fakeApi(base)
    renderPage(<DiffTimelinePage />)
    await waitFor(() => api.find('GET', '/databases/prod/diff-events'))
    chooseDatabase('staging')
    await waitFor(() => api.find('GET', '/databases/staging/diff-events'))
    await answer(api.find('GET', '/databases/staging/diff-events'), { events: [event('staging')], total: 1 })
    await answer(api.find('GET', '/databases/prod/diff-events'), { events: [event('prod')], total: 1 })
    expect(screen.getByText('staging_table')).toBeInTheDocument()
    expect(screen.queryByText('prod_table')).toBeNull()
  })

  it('a snapshot of the first database does not bring its result or its changes back', async () => {
    const api = fakeApi({ ...base, 'GET /databases/prod/diff-events': { events: [event('prod')], total: 1 }, 'GET /databases/staging/diff-events': { events: [event('staging')], total: 1 } })
    renderPage(<DiffTimelinePage />)
    await screen.findByText('prod_table')
    fireEvent.click(screen.getByRole('button', { name: 'Snapshot now' }))
    chooseDatabase('staging')
    await screen.findByText('staging_table')
    await answer(api.find('POST', '/databases/prod/snapshot'), [{ table_name: 'snapshot_of_prod', row_count: 1, diff_count: 0, first_ever: false, unchanged: true }])
    expect(screen.queryByText('snapshot_of_prod')).toBeNull()
    expect(screen.queryByText('prod_table')).toBeNull()
    expect(screen.getByText('staging_table')).toBeInTheDocument()
  })

  it.each([
    ['schema', 'schema-changes', 'Kind', 'TABLE_ADDED', (m: string) => ({ changes: [{ id: m, table_name: m, column_name: '', kind: 'TABLE_ADDED', old_value: '', new_value: '', detected_at: '2026-01-01T00:00:00Z' }], total: 1 })],
    ['anomalies', 'anomalies', 'Kind', 'ANOMALY_VOLUME_SPIKE', (m: string) => ({ anomalies: [{ id: m, table_name: m, kind: 'ANOMALY_VOLUME_SPIKE', detail: '', detected_at: '2026-01-01T00:00:00Z' }], total: 1 })],
  ])('the %s tab keeps the filter chosen last', async (view, path, label, kind, page) => {
    const api = fakeApi(base)
    renderPage(<DiffTimelinePage />, `/?view=${view}`)
    await waitFor(() => api.find('GET', `/databases/prod/${path}`))
    const first = api.find('GET', `/databases/prod/${path}`)
    fireEvent.change(screen.getByLabelText(label), { target: { value: kind } })
    await waitFor(() => expect(api.find('GET', `/databases/prod/${path}`)).not.toBe(first))
    await answer(api.find('GET', `/databases/prod/${path}`), page('second_choice'))
    await answer(first, page('first_choice'))
    expect(screen.getByText('second_choice')).toBeInTheDocument()
    expect(screen.queryByText('first_choice')).toBeNull()
  })
})

describe('Data Integrity', () => {
  it('shows the checks and rules of the database on screen', async () => {
    const api = fakeApi(base)
    renderPage(<DataIntegrityPage />)
    await waitFor(() => api.find('GET', '/databases/prod/quality-rules'))
    chooseDatabase('staging')
    await waitFor(() => api.find('GET', '/databases/staging/quality-rules'))
    const answers = (db: string): Record<string, unknown> => ({
      'integrity-check': [{ FromTable: `${db}_integrity`, FromColumn: 'c', ToTable: 'p', ToColumn: 'id', OrphanedRows: 1 }],
      'coverage-check': [{ Table: `${db}_coverage`, Kind: 'no_primary_key', Detail: '', Other: '' }],
      'invalid-objects': { Supported: true, Objects: [{ Owner: '', ObjectName: `${db}_object`, ObjectType: 'VIEW' }] },
      'scan-footprint': [{ table_name: `${db}_footprint`, strategy: 'full', run_count: 1, avg_duration_ms: 1, last_duration_ms: 1, total_rows_scanned: 1, last_run_at: '2026-01-01T00:00:00Z' }],
      'quality-rules': [{ id: db, database_id: db, name: '', table: `${db}_rule`, kind: 'not_null', columns: ['a'], min: null, max: null, enabled: true, last_status: 'PASS', last_count: 0, last_error: '', last_run_at: null }],
    })
    for (const db of ['staging', 'prod']) for (const [path, body] of Object.entries(answers(db))) await answer(api.find('GET', `/databases/${db}/${path}`), body)
    for (const what of ['integrity', 'coverage', 'object', 'footprint', 'rule']) {
      expect(document.body.textContent).toContain(`staging_${what}`)
      expect(document.body.textContent).not.toContain(`prod_${what}`)
    }
  })
})

describe('periods and filters', () => {
  it('Dashboard keeps the period chosen last', async () => {
    const api = fakeApi({ ...base, 'GET /system-events': { events: [], total: 0 } })
    renderPage(<DashboardPage />)
    const board = (name: string) => ({ databases: [{ ...twoDatabases[0], name, changes_24h: 0, changes_prev_24h: 0, schema_changes_7d: 0, anomalies_7d: 0, daily: [] }], attention: [], top_tables: [], recent: [], dumps: null })
    await waitFor(() => api.find('GET', '/dashboard'))
    const first = api.find('GET', '/dashboard')
    fireEvent.change(screen.getAllByRole('combobox')[0], { target: { value: '30' } })
    await waitFor(() => expect(api.find('GET', '/dashboard')).not.toBe(first))
    await answer(api.find('GET', '/dashboard'), board('thirty_days'))
    await answer(first, board('fourteen_days'))
    expect(document.body.textContent).toContain('thirty_days')
    expect(document.body.textContent).not.toContain('fourteen_days')
  })

  it.each([
    ['System Health', <SystemHealthPage key="s" />, '/system-events', 'severity', 'ERROR', (m: string) => ({ events: [{ ID: m, Severity: 'ERROR', EventType: m, SourceModule: 'x', Message: m, DatabaseID: null, MetadataJSON: '', CreatedAt: '2026-01-01T00:00:00Z' }], total: 1 })],
    ['Audit log', <AuditLogPage key="a" />, '/audit-log', 'method', 'POST', (m: string) => ({ entries: [{ id: m, actor_id: m, actor_name: m, method: 'POST', route: '/x', params: '', body: '', status: 200, created_at: '2026-01-01T00:00:00Z' }], total: 1 })],
  ])('%s keeps the filter chosen last', async (_name, page, path, field, value, body) => {
    const api = fakeApi(base)
    renderPage(page, `/?${field}=${value}`)
    await waitFor(() => api.find('GET', path))
    const first = api.find('GET', path)
    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }))
    await waitFor(() => expect(api.find('GET', path)).not.toBe(first))
    await answer(api.find('GET', path), body('second_choice'))
    await answer(first, body('first_choice'))
    expect(document.body.textContent).toContain('second_choice')
    expect(document.body.textContent).not.toContain('first_choice')
  })
})

describe('Anonymized export', () => {
  it('a review of the old rules is not shown for the new ones', async () => {
    const api = fakeApi({ ...base, 'GET /anonymization-templates': { templates: [], fake_kinds: [] } })
    const first = { template_id: 'first', rules: [] }
    const second = { template_id: 'second', rules: [] }
    function Panel() {
      const [value, setValue] = useState(first)
      return (
        <>
          <button onClick={() => setValue(second)}>other rules</button>
          <AnonymizePanel databaseId="prod" value={value} onChange={() => {}} />
        </>
      )
    }
    renderPage(<Panel />)
    fireEvent.click(await screen.findByRole('button', { name: /review/i }))
    await waitFor(() => api.find('POST', '/databases/prod/anonymize/plan'))
    fireEvent.click(screen.getByText('other rules'))
    await answer(api.find('POST', '/databases/prod/anonymize/plan'), [{ table: 'plan_of_first_rules', columns: [] }])
    expect(within(document.body).queryByText('plan_of_first_rules')).toBeNull()
  })
})
