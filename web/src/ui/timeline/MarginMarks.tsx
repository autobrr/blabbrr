import { useState } from "react"

import type { MarginLine } from "@/core/presentation"

const mostMarks = 4
const freshMs = 3000

export function MarginMarks({ text, lines }: { readonly text: string; readonly lines: readonly MarginLine[] }) {
  const [since] = useState(() => Date.now() - freshMs)
  return (
    <div className="margin-marks" role="note" aria-label={text} data-margin={lines[0]?.id}>
      {lines.slice(-mostMarks).map((line) => (
        <span key={line.id} className="margin-mark" data-mark={line.mark} data-fresh={line.ts > since ? "" : undefined} />
      ))}
    </div>
  )
}
