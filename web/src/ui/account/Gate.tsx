import { useEffect, useId, useState, type SubmitEvent } from "react"

import { gatePanel, gateProblem, type GateMode } from "@/core/presentation"

import { useBrowserSignIn, useLookups, useSession, useSessionState } from "../kit"
import { Button, Checkbox, Label } from "../primitives"
import { Field, nameInput, useWork } from "./fields"

export function Gate({ mode }: { readonly mode: GateMode }) {
  const session = useSession()
  const { secure } = useLookups()
  const signIn = useBrowserSignIn()
  const titleId = useId()
  const [draft, setDraft] = useState({ username: "", password: "", again: "" })
  const [remember, setRemember] = useState(signIn.remember)
  const [work, run] = useWork()
  const access = useSessionState((state) => state.access)
  const panel = gatePanel(mode, work.kind === "checking", access)
  const [provider, setProvider] = useState<"blocked" | "failed" | { cancel: () => void } | null>(signIn.failed ? "failed" : null)
  const waiting = provider !== null && typeof provider === "object"
  useEffect(() => waiting ? provider.cancel : undefined, [waiting, provider])
  const openProvider = () => {
    if (waiting || panel.oidc?.unavailable) {
      setProvider(null)
      if (!waiting) void session.retryProvider()
    } else {
      setProvider(signIn.start(remember, () => setProvider("failed")))
    }
  }
  const problem = typeof provider === "string" && !panel.oidc?.unavailable ? panel.oidc?.[provider]
    : work.kind === "refused" ? work.reason : undefined
  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!panel.action || panel.disabled || waiting) return
    setProvider(null)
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
      try {
        if (mode === "setup") await session.setUp({ username, password })
        else await session.signIn({ username, password, rememberMe: remember })
      } catch (error) {
        if (!secure()) setDraft({ username: draft.username, password: "", again: "" })
        throw error
      }
    })
  }

  return (
    <main className="gate">
      <form className="gate-card" aria-labelledby={titleId} aria-busy={panel.disabled} noValidate onSubmit={submit}>
        <p className="brand">blabbrr</p>
        <h1 id={titleId} className="gate-title">{panel.title}</h1>
        {panel.hint !== undefined && <p className="setup-hint">{panel.hint}</p>}
        {(panel.fields.length > 0 || panel.remember) && (
          <div className="gate-fields" inert={waiting}>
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
          </div>
        )}
        {waiting ? (
          <p className="setup-hint" role="status">{panel.oidc?.waiting}</p>
        ) : (panel.action || problem) && (
          <p className="form-error" role="alert" data-shown={problem ? "" : undefined}>
            {problem ?? " "}
          </p>
        )}
        {panel.action && <Button type="submit" disabled={panel.disabled || waiting}>{panel.action}</Button>}
        {panel.oidc?.unavailable && <p className="setup-hint" role="status">{panel.oidc.unavailable}</p>}
        {panel.oidc && (
          <Button
            type="button"
            variant={panel.action ? "outline" : "default"}
            disabled={panel.disabled}
            onClick={openProvider}
          >
            {waiting ? panel.oidc.cancel : panel.oidc.action}
          </Button>
        )}
      </form>
    </main>
  )
}
