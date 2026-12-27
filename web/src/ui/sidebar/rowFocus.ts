import { useLayoutEffect, useRef } from "react"

import type { BufferId } from "@/protocol"

let leaving: BufferId | null = null

export function useRowFocus(id: BufferId) {
  const row = useRef<HTMLButtonElement>(null)
  useLayoutEffect(() => {
    const button = row.current
    if (leaving === id) button?.focus()
    return () => {
      if (!button?.matches(":focus-visible")) return
      leaving = id
      queueMicrotask(() => { leaving = null })
    }
  }, [id])
  return row
}
