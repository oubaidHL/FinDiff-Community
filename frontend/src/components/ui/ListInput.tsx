// SPDX-License-Identifier: AGPL-3.0-only

import { useState, type InputHTMLAttributes } from 'react'

const parse = (text: string) => text.split(',').map((s) => s.trim()).filter(Boolean)

// A comma-separated list in one text field. The raw text is kept while typing:
// re-joining the parsed list on every key would delete the comma just typed.
export default function ListInput({ value, onChange, ...rest }: { value: string[]; onChange: (list: string[]) => void } & Omit<InputHTMLAttributes<HTMLInputElement>, 'value' | 'onChange'>) {
  const [text, setText] = useState(value.join(', '))
  const shown = parse(text).join('\n') === value.join('\n') ? text : value.join(', ')
  return (
    <input
      {...rest}
      value={shown}
      onChange={(e) => {
        setText(e.target.value)
        onChange(parse(e.target.value))
      }}
    />
  )
}
