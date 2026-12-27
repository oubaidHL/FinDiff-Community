// SPDX-License-Identifier: AGPL-3.0-only

import { useState } from 'react'

const STORAGE_PREFIX = 'findiff_onboarding_complete_'

// Per-account (scoped by username), not a single global flag: FinDiff is
// multi-user now, so a shared browser (or an admin who has long since
// completed onboarding) must not hide the first-run tour from a genuinely
// new account logging in for the first time on that same device. Still
// just a "have you seen the tour on this device" convenience, not
// something that needs to follow the account across browsers/devices, so
// localStorage remains the right tool — it just needs to be keyed
// correctly.
export function useOnboarding(username: string | undefined) {
  const storageKey = STORAGE_PREFIX + (username ?? '')

  const [show, setShow] = useState(() => {
    if (!username) return false
    try {
      return localStorage.getItem(storageKey) !== 'true'
    } catch {
      return false
    }
  })

  function complete() {
    try {
      localStorage.setItem(storageKey, 'true')
    } catch {
      // localStorage unavailable (private browsing, etc.) — the tour will
      // just show again next time, which is a harmless degradation.
    }
    setShow(false)
  }

  return { show, complete }
}
