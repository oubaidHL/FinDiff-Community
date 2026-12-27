// SPDX-License-Identifier: AGPL-3.0-only

// Every column of an added or removed row: one name/value pair per item, so a
// value containing spaces cannot be mistaken for the next column.
export default function FieldList({ values, labels = {} }: { values: Record<string, string>; labels?: Record<string, string> }) {
  return (
    <dl className="flex flex-wrap gap-x-4 gap-y-1 text-xs">
      {Object.entries(values).map(([key, value]) => (
        <div key={key} className="flex min-w-0 max-w-full gap-1.5">
          <dt className="shrink-0 text-muted-foreground" title={key}>{labels[key] || key}</dt>
          <dd className="min-w-0 break-words text-foreground">{String(value)}</dd>
        </div>
      ))}
    </dl>
  )
}
