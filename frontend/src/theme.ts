// SPDX-License-Identifier: AGPL-3.0-only

// Light/dark/system theme management. The CSS itself (index.css) already
// defines the light palette on bare :root and a dark override both via
// `@media (prefers-color-scheme: dark)` (system default) and via an
// explicit `:root[data-theme="dark"]` (user override) — this module's only
// job is deciding which `data-theme` attribute (if any) to put on <html>
// and persisting that choice. "system" means no attribute at all, letting
// the media query alone decide, so OS theme changes are picked up live
// with zero JS involvement.
export type ThemePreference = 'light' | 'dark' | 'system'

const STORAGE_KEY = 'findiff_theme'

export function getStoredTheme(): ThemePreference {
  try {
    const stored = localStorage.getItem(STORAGE_KEY)
    if (stored === 'light' || stored === 'dark') return stored
  } catch {
    // localStorage unavailable — fall back to system
  }
  return 'system'
}

export function applyTheme(pref: ThemePreference) {
  const root = document.documentElement
  if (pref === 'system') {
    root.removeAttribute('data-theme')
  } else {
    root.setAttribute('data-theme', pref)
  }
  try {
    if (pref === 'system') localStorage.removeItem(STORAGE_KEY)
    else localStorage.setItem(STORAGE_KEY, pref)
  } catch {
    // per-viewer convenience only; safe to ignore if storage is blocked
  }
}

// Called once, synchronously, before React mounts — applies whatever was
// stored last time so there's no flash of the wrong theme on load.
export function initTheme() {
  applyTheme(getStoredTheme())
}
