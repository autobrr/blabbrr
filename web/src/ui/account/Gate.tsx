import { useId, useState, type SubmitEvent } from "react"

import { gatePanel, gateProblem, type GateMode } from "@/core/presentation"

import { useSession } from "../kit"
import { Button, Checkbox, Label } from "../primitives"
import { Field, nameInput, useWork } from "./fields"

export function Gate({ mode }: { readonly mode: GateMode }) {
  const session = useSession()
  const titleId = useId()
  const [draft, setDraft] = useState({ username: "", password: "", again: "" })
  const [remember, setRemember] = useState(true)
  const [work, run] = useWork()
  const panel = gatePanel(mode, work.kind === "checking")
  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = event.currentTarget
    run(async () => {
      const { password, again } = draft
      const username = draft.username.trim()
      const lengths = { username: username.length, password: Array.from(password).length, again: Array.from(again).length }
      const problem = gateProblem(mode, lengths, password === again)
      if (problem) {
        form.querySelector<HTMLInputElement>(`input[name="${problem.field}"]`)?.focus()
        throw new Error(problem.reason)
      }
      if (mode === "setup") await session.setUp({ username, password })
      else await session.signIn({ username, password, rememberMe: remember })
    })
  }

  return (
    <main className="gate">
      <form className="gate-card" aria-labelledby={titleId} aria-busy={panel.disabled} noValidate onSubmit={submit}>
        <p className="brand">blabbrr</p>
        <h1 id={titleId} className="gate-title">{panel.title}</h1>
        {panel.hint !== undefined && <p className="setup-hint">{panel.hint}</p>}
        {panel.fields.map(({ name, ...field }) => (
          <Field
            key={name}
            name={name}
            {...field}
            {...(name === "username" ? nameInput : { type: "password" })}
            autoFocus={name === "username"}
            value={draft[name]}
            onChange={(event) => setDraft({ ...draft, [name]: event.target.value })}
          />
        ))}
        {panel.remember !== undefined && (
          <Label className="form-check">
            <Checkbox checked={remember} onCheckedChange={(checked) => setRemember(checked === true)} />
            <span>{panel.remember}</span>
          </Label>
        )}
        <p className="form-error" role="alert" data-shown={work.kind === "refused" ? "" : undefined}>
          {work.kind === "refused" ? work.reason : " "}
        </p>
        <Button type="submit" disabled={panel.disabled}>{panel.action}</Button>
      </form>
    </main>
  )
}
