// SPDX-License-Identifier: AGPL-3.0-only

import type { TableScanFootprint } from '@/api/databases'

// Strategies that read only changed rows. Anything else (including the empty
// default) re-reads the whole table every run.
const INCREMENTAL = new Set(['watermark', 'oracle_scn', 'mssql_change_tracking', 'pg_logical', 'mysql_binlog'])

// A full-scan table is worth tuning when a typical run is slow or reads a lot
// of rows. Thresholds are deliberately conservative: a hint that fires on
// small tables teaches operators to ignore it.
export const SLOW_AVG_MS = 5_000
export const BIG_ROWS_PER_RUN = 100_000

export function isFullScan(strategy: string): boolean {
  return !INCREMENTAL.has(strategy)
}

export function rowsPerRun(f: TableScanFootprint): number {
  return f.run_count > 0 ? Math.round(f.total_rows_scanned / f.run_count) : 0
}

// Total time FinDiff has spent on this table in the window: the figure that
// decides which table to tune first.
export function totalCostMs(f: TableScanFootprint): number {
  return f.avg_duration_ms * f.run_count
}

export function shouldSuggestIncremental(f: TableScanFootprint): boolean {
  return isFullScan(f.strategy) && (f.avg_duration_ms >= SLOW_AVG_MS || rowsPerRun(f) >= BIG_ROWS_PER_RUN)
}

export function sortByCost(rows: TableScanFootprint[]): TableScanFootprint[] {
  return [...rows].sort((a, b) => totalCostMs(b) - totalCostMs(a))
}

// The scan strategies a user may pick for a table, by database engine.
const ENGINE_STRATEGY: Record<string, string> = {
  oracle: 'oracle_scn',
  mssql: 'mssql_change_tracking',
  postgres: 'pg_logical',
  mysql: 'mysql_binlog',
  mariadb: 'mysql_binlog',
}

export function strategiesFor(engine: string): string[] {
  const own = ENGINE_STRATEGY[engine]
  return own ? ['full', 'watermark', own] : ['full', 'watermark']
}

// Whether a column can grow with each change: text, yes/no and binary columns cannot.
export function canBeWatermark(dataType: string): boolean {
  return !/bool|^bit|char|text|json|uuid|uniqueid|lob|bytea|binary|^raw|xml|enum|^set|interval|\[\]|array/i.test(dataType)
}
