// SPDX-License-Identifier: AGPL-3.0-only

export function parseValues(json: string): Record<string, string> {
  if (!json) return {}
  try {
    return JSON.parse(json)
  } catch {
    return {}
  }
}

export interface FieldChange {
  key: string
  oldValue: string
  newValue: string
}

export function diffFields(oldValues: Record<string, string>, newValues: Record<string, string>): FieldChange[] {
  const keys = new Set([...Object.keys(oldValues), ...Object.keys(newValues)])
  const changed: FieldChange[] = []
  for (const key of keys) {
    if (oldValues[key] !== newValues[key]) {
      changed.push({ key, oldValue: oldValues[key] ?? '—', newValue: newValues[key] ?? '—' })
    }
  }
  return changed
}

// Without a primary key a row is known by its content only, so it has no history of its own.
export function hasRowHistory(event: { RowPrimaryKey: string }): boolean {
  return !event.RowPrimaryKey.startsWith('nopk:')
}
