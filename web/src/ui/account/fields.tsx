import { actionLabels } from "@/core/presentation"
import { useId, useRef, useState, type ComponentProps } from "react"

import { Input, Label } from "../primitives"

export type Work = { readonly kind: "idle" } | { readonly kind: "checking" } | { readonly kind: "refused"; readonly reason: string }

export function useWork(): [Work, (task: () => Promise<void>) => void] {
  const [work, setWork] = useState<Work>({ kind: "idle" })
  const busy = useRef(false)
  const run = (task: () => Promise<void>) => {
    if (busy.current) {
      return
    }
    busy.current = true
    setWork({ kind: "checking" })
    task()
      .then(
        () => setWork({ kind: "idle" }),
        (error: unknown) => setWork({ kind: "refused", reason: error instanceof Error ? error.message : actionLabels.failed }),
      )
      .finally(() => {
        busy.current = false
      })
  }
  return [work, run]
}

export const nameInput = { autoCapitalize: "none", autoCorrect: "off", spellCheck: false } as const

export function Field({ label, hint, ...input }: { readonly label: string; readonly hint?: string } & ComponentProps<typeof Input>) {
  const id = useId()
  return (
    <div className="form-field">
      <Label htmlFor={id}>{label}</Label>
      <Input id={id} required {...input} />
      {hint !== undefined && <small>{hint}</small>}
    </div>
  )
}
