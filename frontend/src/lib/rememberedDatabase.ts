// SPDX-License-Identifier: AGPL-3.0-only

// A single, shared "last database I looked at" preference — used to
// initialize the database selector on any page that has one (Diff
// Timeline, Data Integrity, Drift View, Dashboard), so switching pages and
// coming back doesn't reset the selection back to whatever database
// happens to be first in the list.
const STORAGE_KEY = 'findiff_last_database_id'

export function getRememberedDatabaseId(): string | null {
  try {
    return localStorage.getItem(STORAGE_KEY)
  } catch {
    return null
  }
}

export function setRememberedDatabaseId(id: string) {
  try {
    localStorage.setItem(STORAGE_KEY, id)
  } catch {
    // per-viewer convenience only; safe to ignore if storage is blocked
  }
}
