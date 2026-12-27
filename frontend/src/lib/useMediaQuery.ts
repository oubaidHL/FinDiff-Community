// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useState } from 'react'

// Tracks a CSS media query so layout decisions that Tailwind classes cannot
// express (e.g. making a hidden menu inert) follow the same breakpoint.
//
// It re-evaluates on the MediaQueryList `change` event AND on window `resize`:
// some environments (device emulation, embedded webviews) resize the viewport
// without dispatching `change`, which would leave a stale value and, here, a
// menu that is visually hidden but still keyboard-reachable.
export function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() => typeof window !== 'undefined' && window.matchMedia(query).matches)
  useEffect(() => {
    const mq = window.matchMedia(query)
    const update = () => setMatches(window.matchMedia(query).matches)
    update()
    mq.addEventListener('change', update)
    window.addEventListener('resize', update)
    return () => {
      mq.removeEventListener('change', update)
      window.removeEventListener('resize', update)
    }
  }, [query])
  return matches
}
