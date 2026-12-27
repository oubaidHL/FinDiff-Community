// SPDX-License-Identifier: AGPL-3.0-only

// Copies text and says whether it worked. navigator.clipboard only exists on
// https:// and localhost; FinDiff is often opened as http://server:8080, where
// the older selection-based copy is the only one browsers allow.
export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    // not available or refused: try the fallback
  }
  const previous = document.activeElement as HTMLElement | null
  const area = document.createElement('textarea')
  area.value = text
  area.style.position = 'fixed'
  area.style.opacity = '0'
  document.body.appendChild(area)
  area.select()
  try {
    return document.execCommand('copy')
  } catch {
    return false
  } finally {
    area.remove()
    previous?.focus?.()
  }
}
