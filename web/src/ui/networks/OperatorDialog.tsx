import { X } from "lucide-react"
import { useId, useLayoutEffect, useRef, useState } from "react"

import { operatorPanel } from "@/core/presentation"

import { Panel, SecretInput, SheetForm, TextInput, useSession } from "../kit"
import { Button, Label } from "../primitives"

export function OperatorDialog({ prompt }: { prompt: Parameters<typeof operatorPanel>[0] }) {
  const session = useSession()
  const form = operatorPanel(prompt)
  return (
    <Panel name="operator" open onClose={session.cancelOperator} title={form.title}>
      <header className="sheet-head">
        <p className="sheet-title truncate" title={form.title} aria-hidden>{form.title}</p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" onClick={session.cancelOperator}><X aria-hidden /></Button>
      </header>
      <OperatorForm form={form} />
    </Panel>
  )
}

function OperatorForm({ form }: { form: ReturnType<typeof operatorPanel> }) {
  const session = useSession()
  const id = useId()
  const name = useRef<HTMLInputElement>(null)
  const password = useRef<HTMLInputElement>(null)
  const [ready, setReady] = useState(false)
  const check = () => setReady(!!name.current?.value.trim() && !!password.current?.value)

  useLayoutEffect(() => {
    const field = password.current
    return () => { if (field) field.value = "" }
  }, [])

  useLayoutEffect(() => {
    if (form.error) (name.current?.value ? password : name).current?.focus()
  }, [form.error])

  const submit = () => {
    if (form.busy || !ready || !password.current || !name.current) return
    const secret = password.current.value
    password.current.value = ""
    setReady(false)
    void session.signInOperator(name.current.value, secret)
  }

  return (
    <SheetForm
      onSubmit={submit}
      error={null}
      actions={<>
        <Button type="button" variant="outline" onClick={session.cancelOperator}>{form.cancel}</Button>
        <Button type="submit" disabled={!ready || form.busy}>{form.action}</Button>
      </>}
    >
      <div className="form-field">
        <Label htmlFor={id}>{form.nameLabel}</Label>
        <TextInput id={id} ref={name} onChange={check} defaultValue={form.name} data-first-field={form.name ? undefined : ""} disabled={form.busy} />
      </div>
      <div className="form-field">
        <Label htmlFor={id + "-password"}>{form.passwordLabel}</Label>
        <SecretInput revealable={false} id={id + "-password"} ref={password} onChange={check} data-first-field={form.name ? "" : undefined} disabled={form.busy} />
        {form.error && <p className="form-error" data-shown="" role="alert">{form.error}</p>}
      </div>
    </SheetForm>
  )
}
