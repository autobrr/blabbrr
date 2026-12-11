import { useId, useState, type SubmitEvent } from "react"

import { useSession, useSessionState } from "../kit"
import { Button, toast } from "../primitives"
import { Field, minPasswordLength, useWork } from "./fields"

export function useAccountSummary(): string {
  const username = useSessionState((state) => state.username)
  return username === null ? "Your account" : `Signed in as ${username}`
}

export function AccountSettings() {
  const session = useSession()
  const username = useSessionState((state) => state.username)
  const passwordId = useId()
  const deviceId = useId()
  const [current, setCurrent] = useState("")
  const [next, setNext] = useState("")
  const [again, setAgain] = useState("")
  const [changing, change] = useWork()
  const [leaving, leave] = useWork()

  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    change(async () => {
      if (next !== again) {
        throw new Error("The two new passwords are not the same.")
      }
      await session.changePassword(current, next)
      setCurrent("")
      setNext("")
      setAgain("")
      toast.success("Password changed. Every other device is signed out.")
    })
  }

  return (
    <>
      <section className="setting" aria-labelledby={passwordId}>
        <h3 id={passwordId}>Password</h3>
        <form className="account-form" aria-busy={changing.kind === "checking"} onSubmit={submit}>
          <input type="text" name="username" autoComplete="username" value={username ?? ""} readOnly hidden />
          <Field label="Current password" type="password" autoComplete="current-password" value={current} onChange={(event) => setCurrent(event.target.value)} />
          <Field
            label="New password"
            type="password"
            autoComplete="new-password"
            minLength={minPasswordLength}
            hint={`At least ${minPasswordLength} characters. Changing it signs out every other device.`}
            value={next}
            onChange={(event) => setNext(event.target.value)}
          />
          <Field label="New password again" type="password" autoComplete="new-password" minLength={minPasswordLength} value={again} onChange={(event) => setAgain(event.target.value)} />
          <p className="form-error" role="alert" data-shown={changing.kind === "refused" ? "" : undefined}>
            {changing.kind === "refused" ? changing.reason : " "}
          </p>
          <Button type="submit" disabled={changing.kind === "checking"}>
            {changing.kind === "checking" ? "Changing the password" : "Change password"}
          </Button>
        </form>
      </section>
      <section className="setting" aria-labelledby={deviceId}>
        <h3 id={deviceId}>This device</h3>
        <p className="settings-hint">{username === null ? "You are signed in." : `You are signed in as ${username}.`}</p>
        <p className="form-error" role="alert" data-shown={leaving.kind === "refused" ? "" : undefined}>
          {leaving.kind === "refused" ? leaving.reason : " "}
        </p>
        <Button type="button" variant="outline" disabled={leaving.kind === "checking"} onClick={() => leave(() => session.signOut())}>
          {leaving.kind === "checking" ? "Signing out" : "Sign out"}
        </Button>
      </section>
    </>
  )
}
