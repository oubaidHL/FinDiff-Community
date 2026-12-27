// SPDX-License-Identifier: AGPL-3.0-only

// A tiny bar strip of daily totals. Decorative: the numbers next to it carry the meaning.
export default function Sparkline({ values, className }: { values: number[]; className?: string }) {
  const max = Math.max(1, ...values)
  const w = 100 / Math.max(1, values.length)
  return (
    <svg viewBox="0 0 100 24" preserveAspectRatio="none" className={className} aria-hidden="true" focusable="false">
      {values.map((v, i) => {
        const h = v === 0 ? 1 : Math.max(2, (v / max) * 22)
        return <rect key={i} x={i * w + w * 0.15} y={24 - h} width={w * 0.7} height={h} rx={0.8} fill="currentColor" opacity={v === 0 ? 0.25 : 0.9} />
      })}
    </svg>
  )
}
