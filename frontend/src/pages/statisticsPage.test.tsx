// SPDX-License-Identifier: AGPL-3.0-only

import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { StatsView } from '@/api/statistics'
import '@/i18n'
import { admin, fakeApi, renderPage } from '@/test/fakeApi'
import StatisticsPage from './StatisticsPage'

beforeEach(() => localStorage.clear())
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const none = { total: 0, stale: 0, missing: 0, locked: 0 }
const at = '2026-03-01T02:00:00Z'
const view: StatsView = {
  engine: 'oracle',
  settings: { enabled: true, interval_minutes: 360, large_rows: 1000000, max_age_days: 30, grace_hours: 48, stale: true, missing: true, locked: true, failed: true, slow: true, no_run_hours: 48, jobs: [] },
  checked_at: at,
  read_at: at,
  last_error: '',
  findings: [{ key: 'k', kind: 'STATS_STALE', subject: 'DWH.SALES', table: 'DWH.SALES', seen: 'Too many rows changed.', expected: 'Fresh ones.', first_seen_at: at, alert_after: at, alerted_at: null }],
  silences: [],
  report: {
    tables: [{ table: 'DWH.SALES', kind: 'table', last_analyzed: at, num_rows: 1200, changes: 400, stale_after: null, stale: true, missing: false, locked: 'ALL', auto_off: false, incremental: true, watched: true, parts: { ...none, total: 2, missing: 1 }, indexes: none }],
    runs: [
      { id: '2', source: 'scheduler', name: 'DWH.NIGHTLY', status: 'failed', raw_status: 'FAILED', start: at, end: at, seconds: 192, error: 'ORA-20005: object statistics are locked' },
      { id: '1', source: 'auto', name: 'auto', status: 'completed', raw_status: 'SUCCEEDED', start: at, end: at, seconds: 5 },
    ],
    gaps: [{ part: 'jobs', views: ['DBA_SCHEDULER_JOBS'], grants: ['GRANT SELECT ON SYS.DBA_SCHEDULER_JOBS TO findiff_reader;'], partial: false }],
    settings: [],
    runs_known: true,
  },
}

function open(role = 'admin') {
  const api = fakeApi({
    'GET /auth/me': { ...admin, role },
    'GET /databases': [{ id: 'dwh', name: 'dwh', engine_type: 'oracle', snapshot_interval_seconds: 900, is_active: true, created_at: at }],
    'GET /databases/dwh/statistics': view,
    'POST /databases/dwh/statistics/silences': { id: 's' },
  })
  renderPage(<StatisticsPage />)
  return api
}

it('shows the state of a table, its partitions, the runs and the missing grants', async () => {
  const api = open()
  const table = within(await screen.findByRole('group', { name: 'Tables' }))
  for (const badge of ['Stale', 'Locked', 'Incremental', 'Watched']) expect(table.getByText(badge)).toBeInTheDocument()
  expect(table.getByText(/1 missing/)).toBeInTheDocument()
  fireEvent.click(table.getByRole('button', { name: /Show partitions/ }))
  await waitFor(() => api.find('GET', '/databases/dwh/statistics/parts'))
  api.find('GET', '/databases/dwh/statistics/parts').answer([{ table: 'DWH.SALES', kind: 'partition', name: 'P2', last_analyzed: null, num_rows: null, changes: null, stale_after: null, stale: false, missing: true, auto_off: false, incremental: false }])
  expect(await table.findByText('P2')).toBeInTheDocument()
  expect(table.getByText('Never')).toBeInTheDocument()

  const runs = within(screen.getByRole('group', { name: 'Gather runs' }))
  expect(runs.getByText('3 min 12 s')).toBeInTheDocument()
  expect(runs.getByText(/ORA-20005/)).toBeInTheDocument()
  fireEvent.click(screen.getByLabelText('Only runs with a problem'))
  expect(runs.queryByText('Completed')).toBeNull()
  expect(screen.getByText(/no right on DBA_SCHEDULER_JOBS/)).toBeInTheDocument()
  expect(document.body.textContent).toContain('GRANT SELECT ON SYS.DBA_SCHEDULER_JOBS TO findiff_reader;')
})

it('snoozes a problem', async () => {
  const api = open()
  fireEvent.change(await screen.findByRole('combobox', { name: /Snooze Stale statistics/ }), { target: { value: '7' } })
  await waitFor(() => expect(api.find('POST', '/databases/dwh/statistics/silences').body).toEqual({ kind: 'STATS_STALE', subject: 'DWH.SALES', key: '', hours: 168 }))
})

it('gives a viewer nothing to change', async () => {
  open('viewer')
  await screen.findByRole('group', { name: 'Tables' })
  expect(screen.queryByRole('button', { name: 'Check now' })).toBeNull()
  expect(screen.queryByRole('combobox', { name: /Snooze/ })).toBeNull()
})
