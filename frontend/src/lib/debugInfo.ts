// SPDX-License-Identifier: AGPL-3.0-only

import type { VersionStatus } from '@/api/version'

// What a bug report needs, as text to paste. It is only copied, never sent, and holds nothing about
// databases, users or the address of this installation. Always in English, for whoever reads the report.
export function debugInfo(status: VersionStatus, language: string): string {
  const { build } = status
  return [
    `FinDiff: ${status.current}${build?.commit ? ` (${build.commit})` : ''}`,
    build && `Server: ${build.platform}, ${build.go}`,
    `Update check: ${status.enabled ? 'on' : 'off'}`,
    `Language: ${language}`,
    `Window: ${window.innerWidth}x${window.innerHeight}`,
    `Browser: ${navigator.userAgent}`,
  ]
    .filter(Boolean)
    .join('\n')
}
