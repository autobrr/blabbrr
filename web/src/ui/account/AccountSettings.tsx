import { useId, useState, type SubmitEvent } from "react"

import { accountPanel, checkPassword, layout } from "@/core/presentation"

import { useLookups, useSession, useSessionState } from "../kit"
import { Button, toast } from "../primitives"
import { Field, useWork } from "./fields"

const empty = { current: "", next: "", again: "" }

export function AccountSettings() {
  const session = useSession()
  const { secure } = useLookups()
  const username = useSessionState((state) => state.username)
  const passwordId = useId()
  const deviceId = useId()
  const method = useSessionState((state) => state.method)
  const mode = useSessionState((state) => state.access.mode)
  const uploads = useSessionState((state) => state.uploads.size)
  const panel = accountPanel(username, method, mode, uploads)
  const [draft, setDraft] = useState(empty)
  const [changing, change] = useWork()
  const [leaving, leave] = useWork()

  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    change(async () => {
      const { current, next, again } = draft
      const lengths = {
        current: Array.from(current).length,
        next: Array.from(next).length,
        again: Array.from(again).length,
      }
      const check = checkPassword(lengths, next === again)
      if (check.kind === "invalid") throw new Error(check.reason)
      try {
        await session.submitForm(session.changePassword(current, next))
      } catch (error) {
        if (!secure()) setDraft(empty)
        throw error
      }
      setDraft(empty)
      toast.success(check.success, { duration: layout.toastMs })
    })
  }

  return (
    <>
      {panel.fields.length > 0 && (
        <section className="setting" aria-labelledby={passwordId}>
          <h3 id={passwordId}>{panel.password}</h3>
          <form className="account-form" aria-busy={changing.kind === "checking"} onSubmit={submit}>
            <input type="text" name="username" autoComplete="username" value={username ?? ""} readOnly hidden />
            {panel.fields.map(({ name, ...field }) => (
              <Field
                key={name}
                {...field}
                type="password"
                value={draft[name]}
                onChange={(event) => setDraft({ ...draft, [name]: event.target.value })}
              />
            ))}
            <p className="form-error" role="alert" data-shown={changing.kind === "refused" ? "" : undefined}>
              {changing.kind === "refused" ? changing.reason : " "}
            </p>
            <Button type="submit" disabled={changing.kind === "checking"}>
              {changing.kind === "checking" ? panel.changing : panel.change}
            </Button>
          </form>
        </section>
      )}
      <section className="setting" aria-labelledby={deviceId}>
        <h3 id={deviceId}>{panel.device}</h3>
        <p className="settings-hint">{panel.signedIn}</p>
        <p className="form-error" role="alert" data-shown={leaving.kind === "refused" ? "" : undefined}>
          {leaving.kind === "refused" ? leaving.reason : " "}
        </p>
        <Button type="button" variant="outline" disabled={leaving.kind === "checking"} onClick={() => leave(() => session.submitForm(session.signOut()))}>
          {leaving.kind === "checking" ? panel.leaving : panel.logout}
        </Button>
      </section>
    </>
  )
}
