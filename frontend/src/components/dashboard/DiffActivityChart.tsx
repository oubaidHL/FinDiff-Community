// SPDX-License-Identifier: AGPL-3.0-only

import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Table2, BarChart3 } from 'lucide-react'
import { cn } from '@/lib/utils'

export interface DayBucket {
  date: string // YYYY-MM-DD
  insert: number
  update: number
  delete: number
}

const BAR_MAX_WIDTH = 24
const SEGMENT_GAP = 2
const CHART_HEIGHT = 200
const AXIS_HEIGHT = 24

// Fixed series order/colors reusing this app's own diff-semantic tokens
// (already meaningful everywhere else — Diff Timeline, change badges) so
// this chart doesn't introduce a second, competing categorical palette.
const SERIES: { key: keyof Omit<DayBucket, 'date'>; color: string; labelKey: string }[] = [
  { key: 'insert', color: 'var(--diff-insert)', labelKey: 'dashboard.chart.insert' },
  { key: 'update', color: 'var(--diff-update)', labelKey: 'dashboard.chart.update' },
  { key: 'delete', color: 'var(--diff-delete)', labelKey: 'dashboard.chart.delete' },
]

export default function DiffActivityChart({ data }: { data: DayBucket[] }) {
  const { t, i18n } = useTranslation()
  const [hover, setHover] = useState<{ index: number; series: string; value: number; x: number; y: number } | null>(null)
  // This app's diff-semantic colors (green/amber/red, used everywhere from
  // badges to this chart) are three hues whose pairwise adjacency can't all
  // pass a colorblind-safety check at once — amber/red sit too close for
  // full-color readers, green/red is the classic red-green CVD confusion
  // pair. Changing the palette isn't in scope here (it's used across the
  // whole shipped app); the correct mitigation is never gating the data
  // behind color alone, hence the table view as a first-class alternative
  // rather than an afterthought.
  const [view, setView] = useState<'chart' | 'table'>('chart')

  const total = data.reduce((sum, d) => sum + d.insert + d.update + d.delete, 0)
  const maxTotal = Math.max(1, ...data.map((d) => d.insert + d.update + d.delete))
  // Round the axis ceiling to a clean number so gridline labels read as
  // 0 / 5 / 10 rather than an arbitrary max value.
  const niceMax = niceCeiling(maxTotal)

  const width = 640
  const plotHeight = CHART_HEIGHT - AXIS_HEIGHT
  const bandWidth = data.length > 0 ? width / data.length : width
  const barWidth = Math.min(BAR_MAX_WIDTH, bandWidth * 0.6)

  const gridLines = useMemo(() => {
    // Four steps, or five where a quarter would not be a whole number (0 1 2 3 4 5, not 0 1 3 4 5).
    const steps = Number.isInteger(niceMax / 4) ? 4 : 5
    return Array.from({ length: steps + 1 }, (_, i) => (niceMax / steps) * i)
  }, [niceMax])

  // Sparse date labels so 14-30 days of ticks don't collide — show at most ~6.
  const labelEvery = Math.max(1, Math.ceil(data.length / 6))

  if (total === 0) {
    return <p className="py-8 text-center text-sm text-muted-foreground">{t('dashboard.chart.noActivity', { count: data.length })}</p>
  }

  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-4">
          {SERIES.map((s) => (
            <div key={s.key} className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <span className="h-2 w-2 rounded-full" style={{ backgroundColor: s.color }} />
              {t(s.labelKey)}
            </div>
          ))}
        </div>
        <button
          onClick={() => setView((v) => (v === 'chart' ? 'table' : 'chart'))}
          className="flex items-center gap-1 rounded-md border border-border px-2 py-1 text-xs text-muted-foreground hover:bg-muted hover:text-foreground"
        >
          {view === 'chart' ? <Table2 size={12} /> : <BarChart3 size={12} />}
          {view === 'chart' ? t('dashboard.chart.viewAsTable') : t('dashboard.chart.viewAsChart')}
        </button>
      </div>

      {view === 'table' ? (
        <div className="max-h-[240px] overflow-y-auto rounded-md border border-border">
          <div className="overflow-x-auto">
          <table className="w-full table-fixed text-xs">
            <colgroup>
              <col className="w-[30%]" />
              {SERIES.map((s) => (
                <col key={s.key} />
              ))}
            </colgroup>
            <thead className="sticky top-0 bg-card">
              <tr className="border-b border-border text-left text-muted-foreground">
                <th className="px-3 py-2 font-medium">{t('dashboard.chart.date')}</th>
                {SERIES.map((s) => (
                  <th key={s.key} className="px-3 py-2 text-right font-medium">
                    <span className="mr-1.5 inline-block h-1.5 w-1.5 rounded-full align-middle" style={{ backgroundColor: s.color }} />
                    {t(s.labelKey)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {[...data].reverse().map((d) => {
                const dayTotal = d.insert + d.update + d.delete
                return (
                  <tr key={d.date} className={dayTotal === 0 ? 'text-muted-foreground/60' : undefined}>
                    <td className={cn('px-3 py-2', dayTotal > 0 && 'font-medium text-foreground')}>{formatShortDate(d.date, i18n.language)}</td>
                    {SERIES.map((s) => (
                      <td key={s.key} className={cn('px-3 py-2 text-right tabular-nums', dayTotal > 0 && d[s.key] > 0 && 'font-medium text-foreground')}>
                        {d[s.key] > 0 ? d[s.key].toLocaleString() : '–'}
                      </td>
                    ))}
                  </tr>
                )
              })}
            </tbody>
            <tfoot>
              <tr className="border-t border-border bg-muted/50 font-medium text-foreground">
                <td className="px-3 py-2">{t('dashboard.chart.total')}</td>
                {SERIES.map((s) => (
                  <td key={s.key} className="px-3 py-2 text-right tabular-nums">
                    {data.reduce((sum, d) => sum + d[s.key], 0).toLocaleString()}
                  </td>
                ))}
              </tr>
            </tfoot>
          </table>
</div>
        </div>
      ) : (
        // The tooltip floats over the chart; in the text flow it would push the page down on every hover.
        <div className="relative">
        <svg viewBox={`0 0 ${width} ${CHART_HEIGHT}`} className="w-full overflow-visible" role="img" aria-label={t('dashboard.chart.ariaLabel', { count: data.length })}>
        {gridLines.map((val) => {
          const y = plotHeight - (val / niceMax) * plotHeight
          return (
            <g key={val}>
              <line x1={0} x2={width} y1={y} y2={y} stroke="var(--border)" strokeWidth={1} />
              <text x={0} y={y - 4} fontSize={10} fill="var(--muted-foreground)">
                {val.toLocaleString()}
              </text>
            </g>
          )
        })}

        {data.map((d, i) => {
          const x = i * bandWidth + (bandWidth - barWidth) / 2
          let yCursor = plotHeight
          const segments = SERIES.map((s) => {
            const value = d[s.key]
            const h = value > 0 ? Math.max(2, (value / niceMax) * plotHeight - SEGMENT_GAP) : 0
            yCursor -= h + (value > 0 ? SEGMENT_GAP : 0)
            return { ...s, value, y: yCursor + SEGMENT_GAP, h }
          })

          return (
            <g key={d.date}>
              {segments.map(
                (seg) =>
                  seg.value > 0 && (
                    <rect
                      key={seg.key}
                      x={x}
                      y={seg.y}
                      width={barWidth}
                      height={seg.h}
                      rx={seg.y <= segments[0].y ? 4 : 0}
                      fill={seg.color}
                      opacity={hover && hover.index === i && hover.series !== seg.key ? 0.5 : 1}
                      className="cursor-pointer transition-opacity"
                      onMouseEnter={() => setHover({ index: i, series: seg.key, value: seg.value, x: x + barWidth / 2, y: seg.y })}
                      onMouseLeave={() => setHover(null)}
                      tabIndex={0}
                      onFocus={() => setHover({ index: i, series: seg.key, value: seg.value, x: x + barWidth / 2, y: seg.y })}
                      onBlur={() => setHover(null)}
                    />
                  ),
              )}
              {i % labelEvery === 0 && (
                <text x={x + barWidth / 2} y={CHART_HEIGHT - 6} fontSize={10} fill="var(--muted-foreground)" textAnchor="middle">
                  {formatShortDate(d.date, i18n.language)}
                </text>
              )}
            </g>
          )
        })}
        </svg>

      {hover && (
        <div
          className="pointer-events-none absolute z-10"
          style={{ left: `clamp(3.5rem, ${(hover.x / width) * 100}%, calc(100% - 3.5rem))`, top: `calc(${(hover.y / CHART_HEIGHT) * 100}% - 8px)`, transform: 'translate(-50%, -100%)' }}
        >
          <div className="w-max rounded-md border border-border bg-card px-2 py-1 text-xs shadow-md">
            <div className="font-semibold text-foreground">{hover.value.toLocaleString()}</div>
            <div className="text-muted-foreground">
              {t(SERIES.find((s) => s.key === hover.series)?.labelKey ?? '')} · {formatShortDate(data[hover.index].date, i18n.language)}
            </div>
          </div>
        </div>
      )}
        </div>
      )}
    </div>
  )
}

function niceCeiling(value: number): number {
  if (value <= 4) return 4
  const magnitude = Math.pow(10, Math.floor(Math.log10(value)))
  const normalized = value / magnitude
  const niceNormalized = normalized <= 1 ? 1 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10
  return niceNormalized * magnitude
}

function formatShortDate(iso: string, locale: string): string {
  const d = new Date(iso + 'T00:00:00')
  return d.toLocaleDateString(locale, { month: 'short', day: 'numeric' })
}
