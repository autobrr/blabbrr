import { useId, type ReactNode } from "react"

import type { networkSetup } from "@/core/presentation"

import { SecretInput, TextInput } from "../kit"
import { Label } from "../primitives"

type Props = {
  field: networkSetup.Input
  value: string
  onChange: (value: string) => void
  disabled?: boolean
  problem?: string | undefined
  children?: ReactNode
}

export function SetupField({ field, value, onChange, disabled, problem, children }: Props) {
  const id = useId()
  const Component = field.secret ? SecretInput : TextInput
  return (
    <div className="form-field">
      <Label htmlFor={id}>{field.label}</Label>
      <Component id={id} data-field={field.key} required={field.required} placeholder={field.placeholder} disabled={disabled}
        aria-invalid={problem !== undefined || undefined} aria-describedby={problem === undefined ? undefined : id + "problem"} value={value} onChange={(event) => onChange(event.target.value)} />
      {problem !== undefined && <small id={id + "problem"} data-failed="">{problem}</small>}
      {field.hint !== undefined && <small>{field.hint}</small>}
      {children}
    </div>
  )
}
