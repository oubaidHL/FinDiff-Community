// SPDX-License-Identifier: AGPL-3.0-only

// Applied synchronously, before first paint, so switching themes (or an OS-level
// light/dark preference) never flashes the wrong one for a frame. Kept in sync with
// src/theme.ts's storage key and "system" = no attribute convention. A file and not
// an inline script, because the server's content security policy refuses those.
try {
  var storedTheme = localStorage.getItem('findiff_theme')
  if (storedTheme === 'light' || storedTheme === 'dark') {
    document.documentElement.setAttribute('data-theme', storedTheme)
  }
} catch (e) {}
