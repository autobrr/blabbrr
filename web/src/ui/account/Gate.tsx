import { useEffect, useId, useState, type SubmitEvent } from "react"

import { gatePanel, gateProblem, type GateMode } from "@/core/presentation"

import { useSession, useSessionState } from "../kit"
import { Button, Checkbox, Label } from "../primitives"
import { Field, nameInput, useWork } from "./fields"

export function Gate({ mode }: { readonly mode: GateMode }) {
  const session = useSession()
  const titleId = useId()
  const [draft, setDraft] = useState({ username: "", password: "", again: "" })
  const [remember, setRemember] = useState(true)
  const [work, run] = useWork()
  const access = useSessionState((state) => state.access)
  const panel = gatePanel(mode, work.kind === "checking", access)
  const [failed, setFailed] = useState(() => panel.oidc !== undefined && new URLSearchParams(location.search).get("signin") === "failed")
  useEffect(() => {
    if (!failed) return
    const url = new URL(location.href)
    url.searchParams.delete("signin")
    history.replaceState(history.state, "", url)
  }, [failed])
  const problem = work.kind === "refused" ? work.reason : failed && !panel.oidc?.unavailable ? panel.oidc?.failed : undefined
  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!panel.action || panel.disabled) return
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
        {(panel.action || problem) && (
          <p className="form-error" role="alert" data-shown={problem ? "" : undefined}>
            {problem ?? " "}
          </p>
        )}
        {panel.action && <Button type="submit" disabled={panel.disabled}>{panel.action}</Button>}
        {panel.oidc?.unavailable && <p className="setup-hint" role="status">{panel.oidc.unavailable}</p>}
        {panel.oidc && (
          <Button
            type="button"
            variant={panel.action ? "outline" : "default"}
            disabled={panel.disabled}
            onClick={() => {
              setFailed(false)
              if (panel.oidc?.unavailable) void session.retryProvider()
              else location.assign(new URL(`api/auth/oidc/start?remember=${remember}`, document.baseURI))
            }}
          >
            {panel.oidc.action}
          </Button>
        )}
      </form>
    </main>
  )
}
