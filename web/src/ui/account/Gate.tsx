import { minPasswordLength } from "@/core/presentation"
import { useId, useState, type ReactNode, type SubmitEvent } from "react"

import { useSession } from "../kit"
import { Button, Checkbox, Label } from "../primitives"
import { Field, nameInput, useWork, type Work } from "./fields"

function GateForm({ work, title, hint, busy, action, onSubmit, children }: {
  readonly work: Work
  readonly title: string
  readonly hint?: string
  readonly busy: string
  readonly action: string
  readonly onSubmit: () => void
  readonly children: ReactNode
}) {
  const titleId = useId()
  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    onSubmit()
  }
  return (
    <main className="gate">
      <form className="gate-card" aria-labelledby={titleId} aria-busy={work.kind === "checking"} onSubmit={submit}>
        <p className="brand">blabbrr</p>
        <h1 id={titleId} className="gate-title">
          {title}
        </h1>
        {hint !== undefined && <p className="setup-hint">{hint}</p>}
        {children}
        <p className="form-error" role="alert" data-shown={work.kind === "refused" ? "" : undefined}>
          {work.kind === "refused" ? work.reason : " "}
        </p>
        <Button type="submit" disabled={work.kind === "checking"}>
          {work.kind === "checking" ? busy : action}
        </Button>
      </form>
    </main>
  )
}

export function Login() {
  const session = useSession()
  const [username, setUsername] = useState("")
  const [password, setPassword] = useState("")
  const [remember, setRemember] = useState(true)
  const [work, run] = useWork()
  return (
    <GateForm work={work} title="Sign in" busy="Signing in" action="Sign in" onSubmit={() => run(() => session.signIn({ username, password, rememberMe: remember }))}>
      <Field label="Username" autoComplete="username" autoFocus value={username} onChange={(event) => setUsername(event.target.value)} {...nameInput} />
      <Field label="Password" type="password" autoComplete="current-password" value={password} onChange={(event) => setPassword(event.target.value)} />
      <Label className="form-check">
        <Checkbox checked={remember} onCheckedChange={(checked) => setRemember(checked === true)} />
        <span>Stay signed in on this device</span>
      </Label>
    </GateForm>
  )
}

export function Setup() {
  const session = useSession()
  const [username, setUsername] = useState("")
  const [password, setPassword] = useState("")
  const [again, setAgain] = useState("")
  const [work, run] = useWork()
  const submit = () =>
    run(async () => {
      if (password !== again) {
        throw new Error("The two passwords are not the same.")
      }
      await session.setUp({ username, password })
    })
  return (
    <GateForm
      work={work}
      title="Create your account"
      hint="This is the one account for this blabbrr. You sign in with it on every device."
      busy="Creating the account"
      action="Create account"
      onSubmit={submit}
    >
      <Field label="Username" autoComplete="username" autoFocus value={username} onChange={(event) => setUsername(event.target.value)} {...nameInput} />
      <Field
        label="Password"
        type="password"
        autoComplete="new-password"
        minLength={minPasswordLength}
        hint={`At least ${minPasswordLength} characters.`}
        value={password}
        onChange={(event) => setPassword(event.target.value)}
      />
      <Field label="Password again" type="password" autoComplete="new-password" minLength={minPasswordLength} value={again} onChange={(event) => setAgain(event.target.value)} />
    </GateForm>
  )
}
