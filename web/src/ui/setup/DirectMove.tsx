import { directMove, trackerWording } from "@/core/presentation"

import { CertificateNotice, SheetForm } from "../kit"
import { Button, Checkbox, Label } from "../primitives"
import { SetupField } from "./SetupField"

type Props = {
  draft: directMove.Draft
  working: boolean
  error: string | null
  onChange: (draft: directMove.Draft) => void
  onSubmit: () => void
}

export function DirectMove({ draft, working, error, onChange, onSubmit }: Props) {
  const { fields, review } = draft
  const panel = directMove.panel(draft, working, trackerWording)
  const stage = fields["direct-stage"]

  const set = (key: string, value: string) => {
    onChange({ review, fields: { ...fields, [key]: value } })
  }

  const submit = () => {
    if (panel.disabled) return
    if (panel.next) onChange(directMove.step(draft, panel.next))
    else onSubmit()
  }

  return (
    <SheetForm
      key={stage}
      onSubmit={submit}
      error={error ?? (panel.issue || null)}
      actions={<Button type="submit" disabled={panel.disabled}>{panel.action}</Button>}
    >
      {panel.controls.map((field) => {
        switch (field.kind) {
          case "hint": return <p className="setup-hint direct-hint text-pretty" key={field.key}>{field.key === "certificate" ? <CertificateNotice text={field.text} /> : field.text}</p>
          case "choice":
            return (
              <Label key={field.key} className="form-check">
                <input type="radio" name="direct-target" disabled={working} checked={field.checked} onChange={() => set("direct-target", field.value)} />
                <span>{field.label}</span>
              </Label>
            )
          case "check":
            return (
              <Label key={field.key} className="form-check">
                <Checkbox checked={field.checked} disabled={working} onCheckedChange={(on) => set(field.key, on === true ? "yes" : "")} />
                <span>{field.label}</span>
              </Label>
            )
          case "input":
            return (
              <SetupField
                key={field.key}
                field={field}
                value={fields[field.key] ?? ""}
                onChange={(value) => set(field.key, value)}
                disabled={working}
              />
            )
        }
      })}
    </SheetForm>
  )
}
