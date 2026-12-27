// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'
import { mappingsApi, type TableMapping } from '@/api/mappings'

export interface TableLabels {
  table: string // '' when the table has no business label
  columns: Record<string, string> // raw column name -> business label
}

// The business labels from Schema Manager for the tables on screen. Names without a label are
// left out, so callers fall back to the raw name.
export function useTableLabels(databaseId: string | null | undefined, tableNames: string[]): Record<string, TableLabels> {
  const [mappings, setMappings] = useState<TableMapping[]>([])
  const [columns, setColumns] = useState<Record<string, Record<string, string>>>({}) // by mapping id

  useEffect(() => {
    let stale = false
    setMappings([])
    if (databaseId) {
      mappingsApi
        .listTableMappings(databaseId)
        .then((m) => !stale && setMappings(m))
        .catch(() => {})
    }
    return () => {
      stale = true
    }
  }, [databaseId])

  const shown = new Set(tableNames)
  const wanted = mappings.filter((m) => shown.has(m.raw_table_name))
  const wantedIds = wanted.map((m) => m.id).join(',')

  useEffect(() => {
    for (const id of wantedIds ? wantedIds.split(',') : []) {
      mappingsApi
        .listColumnMappings(id)
        .then((cols) => setColumns((prev) => ({ ...prev, [id]: Object.fromEntries(cols.filter((c) => c.business_label).map((c) => [c.raw_column_name, c.business_label])) })))
        .catch(() => {})
    }
  }, [wantedIds])

  return Object.fromEntries(wanted.map((m) => [m.raw_table_name, { table: m.business_label, columns: columns[m.id] ?? {} }]))
}
