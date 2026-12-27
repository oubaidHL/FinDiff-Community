// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef, type RefObject } from 'react'

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'

// Open dialogs, oldest first. Only the last one reacts to the keyboard, so Esc
// in a confirmation does not also close the dialog behind it.
const openDialogs: object[] = []

// Keyboard behaviour every modal dialog needs: focus moves in, Tab stays
// inside, Esc closes, and focus returns to where it was afterwards.
export function useDialogFocus(open: boolean, dialogRef: RefObject<HTMLElement | null>, onClose: () => void) {
  // Callers pass inline functions; depending on onClose directly would re-run
  // the effect (and re-focus the first field) on every keystroke in a form.
  const onCloseRef = useRef(onClose)
  onCloseRef.current = onClose

  useEffect(() => {
    if (!open) return
    const self = {}
    openDialogs.push(self)
    // Remember where focus was so closing the dialog puts it back there;
    // otherwise keyboard users are dropped at the top of the page.
    const previouslyFocused = document.activeElement as HTMLElement | null
    const dialog = dialogRef.current
    const first = dialog?.querySelector<HTMLElement>('[data-autofocus]') ?? dialog?.querySelector<HTMLElement>(FOCUSABLE)
    ;(first ?? dialog)?.focus()

    function handleKey(e: KeyboardEvent) {
      if (openDialogs[openDialogs.length - 1] !== self) return
      if (e.key === 'Escape') {
        onCloseRef.current()
        return
      }
      // Trap Tab inside the dialog: it is modal, so the page behind must not be reachable.
      if (e.key === 'Tab' && dialog) {
        const items = Array.from(dialog.querySelectorAll<HTMLElement>(FOCUSABLE))
        if (items.length === 0) {
          e.preventDefault()
          return
        }
        const firstEl = items[0]
        const lastEl = items[items.length - 1]
        const active = document.activeElement
        if (e.shiftKey && (active === firstEl || active === dialog)) {
          e.preventDefault()
          lastEl.focus()
        } else if (!e.shiftKey && active === lastEl) {
          e.preventDefault()
          firstEl.focus()
        }
      }
    }
    window.addEventListener('keydown', handleKey)
    return () => {
      window.removeEventListener('keydown', handleKey)
      openDialogs.splice(openDialogs.indexOf(self), 1)
      previouslyFocused?.focus?.()
    }
  }, [open, dialogRef])
}
