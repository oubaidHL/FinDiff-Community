// SPDX-License-Identifier: AGPL-3.0-only

import { useCallback, useEffect, useState } from 'react'
import { versionApi, type VersionStatus } from '@/api/version'

const RECHECK_MS = 30 * 60 * 1000

// The running version and whether a newer release exists. The server does the checking (twice a day);
// this only reads its answer, so a page left open for days still learns about a release.
export function useVersion() {
  const [status, setStatus] = useState<VersionStatus | null>(null)

  const refresh = useCallback(() => {
    versionApi.get().then(setStatus).catch(() => undefined)
  }, [])

  useEffect(() => {
    refresh()
    const id = window.setInterval(refresh, RECHECK_MS)
    return () => window.clearInterval(id)
  }, [refresh])

  const checkNow = useCallback(async () => {
    const s = await versionApi.check()
    setStatus(s)
    return s
  }, [])

  return { status, checkNow }
}

const DISMISS_KEY = 'findiff_update_dismissed'

export function isDismissed(version: string): boolean {
  try {
    return localStorage.getItem(DISMISS_KEY) === version
  } catch {
    return false
  }
}

export function dismiss(version: string) {
  try {
    localStorage.setItem(DISMISS_KEY, version)
  } catch {
    /* private mode: the banner just comes back next visit */
  }
}
