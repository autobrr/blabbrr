import { X } from "lucide-react"
import { useId, useLayoutEffect, useRef } from "react"

import { operatorPanel } from "@/core/presentation"

import { Panel, SecretInput, SheetForm, TextInput, useSession } from "../kit"
import { Button, Label } from "../primitives"

export function OperatorDialog({ prompt }: { prompt: Parameters<typeof operatorPanel>[0] }) {
  const session = useSession()
  const form = operatorPanel(prompt)
  const id = useId()
  const name = useRef<HTMLInputElement>(null)
  const password = useRef<HTMLInputElement>(null)

  useLayoutEffect(() => {
    const field = password.current
    return () => { if (field) field.value = "" }
  }, [])

  useLayoutEffect(() => {
    if (form.error) (name.current?.value ? password : name).current?.focus()
  }, [form.error])

  const submit = () => {
    if (form.busy || !password.current || !name.current) return
    const secret = password.current.value
    password.current.value = ""
    void session.signInOperator(name.current.value, secret)
  }

  return (
    <Panel name="conversation" open onClose={session.cancelOperator} title={form.title}>
      <header className="sheet-head">
        <p className="sheet-title" aria-hidden>{form.title}</p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" onClick={session.cancelOperator}><X aria-hidden /></Button>
      </header>
      <SheetForm
        onSubmit={submit}
        error={form.error}
        actions={<>
          <Button type="button" variant="outline" onClick={session.cancelOperator}>{form.cancel}</Button>
          <Button type="submit" disabled={form.busy}>{form.action}</Button>
        </>}
      >
        <div className="form-field">
          <Label htmlFor={id}>{form.nameLabel}</Label>
          <TextInput id={id} ref={name} defaultValue={form.name} data-first-field={form.name ? undefined : ""} disabled={form.busy} />
        </div>
        <div className="form-field">
          <Label htmlFor={id + "-password"}>{form.passwordLabel}</Label>
          <SecretInput revealable={false} id={id + "-password"} ref={password} data-first-field={form.name ? "" : undefined} disabled={form.busy} />
        </div>
      </SheetForm>
    </Panel>
  )
}
