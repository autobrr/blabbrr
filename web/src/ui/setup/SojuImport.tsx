import { useEffect, useId, useLayoutEffect, useRef } from "react"

import { initialSojuLogin, sojuLogin, sojuProgress, sojuSetup, startsWithProgress, trackerWording } from "@/core/presentation"
import type { SojuLogin } from "@/core/transport"
import type { NetworkId, SojuJob, SojuMove } from "@/protocol"

import { CertificateNotice, SheetForm, useLookups, useSession, useSessionState } from "../kit"
import { Button, Checkbox, Label, toast, ToggleGroup, ToggleGroupItem } from "../primitives"
import { SetupField } from "./SetupField"

type Work = { kind: "idle" | "working" } | { kind: "failed"; reason: string } | { kind: "refused"; reason: string; field: string }
type Step =
  | { kind: "login" | "progress" }
  | { kind: "picker"; draft: sojuSetup.Draft }
export type SojuState = { login: SojuLogin; asked?: string; work: Work; step: Step }

const idle: Work = { kind: "idle" }
const withoutPassword = (login: SojuLogin, kind: "login" | "progress"): SojuState => ({ login: { ...login, password: "" }, work: idle, step: { kind } })
const progressAfter = (login: SojuLogin) => withoutPassword(login, "progress")
const anotherLogin = (login: SojuLogin) => withoutPassword(login, "login")

export function startSoju(jobs: ReadonlyMap<NetworkId, SojuJob>, moves: ReadonlyMap<NetworkId, SojuMove>): SojuState {
  return { login: initialSojuLogin, work: idle, step: { kind: startsWithProgress(jobs, moves) ? "progress" : "login" } }
}

export function sojuBack({ login, step }: SojuState): SojuState | null {
  return step.kind === "picker" && step.draft.source === "retry" ? progressAfter(login) : null
}

type Props = { state: SojuState; onChange: (state: SojuState) => void; onDone: () => void }

export function SojuImport({ state, onChange, onDone }: Props) {
  const session = useSession()
  const lookups = useLookups()
  const jobs = useSessionState((state) => state.sojuJobs)
  const moves = useSessionState((state) => state.sojuMoves)
  const support = useSessionState((state) => state.support)
  const { login, step, work } = state
  const working = work.kind === "working"
  const error = work.kind === "failed" || work.kind === "refused" ? work.reason : null
  const status = { jobs, moves, bringsHistory: support["soju-history"] }

  const shown = useRef(true)
  useEffect(() => {
    shown.current = true
    return () => { shown.current = false }
  }, [])

  const run = async (perform: () => Promise<void>, from = state) => {
    if (working) return
    onChange({ ...from, work: { kind: "working" } })
    try {
      await perform()
    } catch (reason) {
      onChange({ ...from, work: { kind: "failed", reason: reason instanceof Error ? reason.message : "Check the connection and try again." } })
    }
  }
  const pick = (draft: sojuSetup.Draft) => onChange({ login, work: working ? work : idle, step: { kind: "picker", draft } })

  const getOldMessages = (network: NetworkId) => run(async () => {
    await session.submitForm(session.bringOldMessages(network))
    onChange(progressAfter(login))
  })
  const tryAgain = (network: NetworkId) => run(async () => {
    const plan = await lookups.planMove(network)
    const { sojuMoves, sojuAttempts } = session.getState()
    pick(sojuSetup.tryAgain(plan, sojuMoves.get(network), sojuAttempts.get(network)))
  })

  switch (step.kind) {
    case "progress":
      return <SojuProgress working={working} error={error} onRetry={(network, move) => void (move ? tryAgain(network) : getOldMessages(network))}
        onAnother={() => onChange(anotherLogin(login))} onDone={onDone} />
    case "login":
      return <SojuLoginForm login={login} working={working} error={error}
        onChange={(login) => onChange(state.asked === undefined || state.asked === login.address.trim() ? { ...state, login, work: idle } : anotherLogin(login))}
        onSubmit={() => void run(async () => {
          pick(sojuSetup.initial(await lookups.previewSoju(login)))
        }, { ...state, asked: login.address.trim() })} />
    case "picker":
      return <SojuPicker draft={step.draft} status={status} work={work} error={error} onChange={pick}
        onRefuse={(draft, reason, field) => onChange({ login, work: { kind: "refused", reason, field }, step: { kind: "picker", draft } })}
        onGet={(network) => void getOldMessages(network)}
        onAnother={() => onChange(anotherLogin(login))}
        onSubmit={() => void run(async () => {
          const { note } = await session.submitForm(sojuSetup.submit(sojuSetup.request(step.draft, status), login, session))
          if (!note) {
            onChange(progressAfter(login))
            return
          }
          toast(note)
          if (shown.current) onDone()
        })} />
  }
}

type PickerProps = {
  draft: sojuSetup.Draft; status: sojuSetup.Status; work: Work; error: string | null
  onChange: (draft: sojuSetup.Draft) => void; onRefuse: (draft: sojuSetup.Draft, reason: string, field: string) => void
  onGet: (network: NetworkId) => void; onAnother: () => void; onSubmit: () => void
}

function SojuPicker({ draft, status, work, error, onChange, onRefuse, onGet, onAnother, onSubmit }: PickerProps) {
  const id = useId()
  const form = useRef<HTMLFormElement>(null)
  const working = work.kind === "working"
  const panel = sojuSetup.panel(draft, status, working, trackerWording)
  const { ways, history } = panel
  const set = (key: string, value: string) => {
    onChange({ ...draft, fields: { ...draft.fields, [key]: value } })
  }
  const refused = work.kind === "refused" && panel.issue?.reason === work.reason ? work : null
  useLayoutEffect(() => {
    const field = refused && form.current?.querySelector<HTMLElement>(`[data-field="${CSS.escape(refused.field)}"]`)
    field?.focus()
    field?.scrollIntoView({ block: "nearest" })
  }, [refused])

  const submit = (element: HTMLFormElement) => {
    if (panel.disabled) return
    if (!panel.issue) {
      onSubmit()
      return
    }
    form.current = element
    const { field, reason, section } = panel.issue
    onRefuse(section ? { ...draft, fields: { ...draft.fields, [section]: "yes" } } : draft, reason, field)
  }

  const check = (key: string, label: string, checked: boolean, hint: string) => (
    <div key={key} className="soju-check">
      <Label className="form-check">
        <Checkbox data-field={key} checked={checked} disabled={working} aria-describedby={hint ? id + key : undefined} onCheckedChange={(on) => set(key, on === true ? "yes" : "")} />
        <span>{label}</span>
      </Label>
      {hint && <small id={id + key}>{hint}</small>}
    </div>
  )
  const control = (field: sojuSetup.Control) => field.nested ? <div key={field.key} className="soju-nested">{shownControl(field)}</div> : shownControl(field)
  const shownControl = (field: sojuSetup.Control) => {
    switch (field.kind) {
      case "hint": return <p className="setup-hint direct-hint text-pretty" key={field.key}>{field.text}</p>
      case "certificate": return <p className="setup-hint" key={field.key}><CertificateNotice text={field.text} /></p>
      case "check": return check(field.key, field.label, field.checked, field.hint)
      case "input": return <SetupField key={field.key} field={field} value={draft.fields[field.key] ?? ""} disabled={working} onChange={(value) => set(field.key, value)} />
    }
  }

  return (
    <SheetForm noValidate onSubmit={submit} error={work.kind === "refused" && !refused ? null : error}
      actions={<Button type="submit" disabled={panel.disabled}>{panel.action}</Button>}>
      {panel.hint && <p className="setup-hint" data-failed={panel.failed ? "" : undefined}>{panel.hint}</p>}
      {ways && (
        <>
          <ToggleGroup type="single" variant="outline" className="w-full" data-field={ways.key} aria-label={ways.label} aria-describedby={id + "way"} disabled={working}
            value={ways.choices.find((choice) => choice.checked)?.value ?? ""} onValueChange={(value) => { if (value) set(ways.key, value) }}>
            {ways.choices.map((choice) => <ToggleGroupItem key={choice.value} value={choice.value} className="min-w-0 flex-1 px-1.5">{choice.label}</ToggleGroupItem>)}
          </ToggleGroup>
          <p id={id + "way"} className="setup-hint">{ways.hint}</p>
        </>
      )}
      {history && check(history.key, history.label, history.checked, history.hint)}
      {panel.historyNote && <p className="setup-hint">{panel.historyNote}</p>}
      {panel.passwordHint && <p className="setup-hint">{panel.passwordHint}</p>}
      {panel.rows.length > 0 && (
        <ul className="soju-list" aria-label={panel.list}>
          {panel.rows.map((row) => (
            <li key={row.key} className="soju-choice">
              <label className="soju-network" data-added={row.selectable ? undefined : ""} data-plain={row.choice ? undefined : ""}>
                {row.choice && <Checkbox data-field={row.key} checked={row.checked} disabled={working || !row.selectable} onCheckedChange={(on) => set(row.key, on === true ? "yes" : "")} />}
                <span className="soju-name">{row.name}</span>
                {[row.detail, row.status, row.note].map((text, index) => text && <span key={index} className="soju-detail">{text}</span>)}
              </label>
              {row.get && (
                <div className="soju-links">
                  <Button type="button" variant="link" className="h-auto p-0 font-normal" disabled={working}
                    aria-label={row.get + " · " + row.name} onClick={() => onGet(row.network)}>
                    {row.get}
                  </Button>
                </div>
              )}
              {(row.controls.length > 0 || row.sections.length > 0) && (
                <div className="soju-setup" role="group" aria-label={row.name}>
                  {row.controls.map(control)}
                  {row.sections.map((section) => (
                    <details key={section.key} open={section.open} onToggle={(event) => {
                      if (event.currentTarget.open !== section.open) set(section.key, section.open ? "" : "yes")
                    }}>
                      <summary aria-label={section.label + " · " + row.name}>{section.label}</summary>
                      {section.open && section.controls.map(control)}
                    </details>
                  ))}
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      {panel.another && (
        <Button type="button" variant="link" className="h-auto justify-self-start p-0 font-normal" disabled={working} onClick={onAnother}>
          {panel.another}
        </Button>
      )}
    </SheetForm>
  )
}

type ProgressProps = {
  working: boolean; error: string | null
  onRetry: (network: NetworkId, move: boolean) => void; onAnother: () => void; onDone: () => void
}

function SojuProgress({ working, error, onRetry, onAnother, onDone }: ProgressProps) {
  const session = useSession()
  useEffect(() => {
    session.watchSoju(true)
    return () => session.watchSoju(false)
  }, [session])
  const jobs = useSessionState((state) => state.sojuJobs)
  const moves = useSessionState((state) => state.sojuMoves)
  const networks = useSessionState((state) => state.networks)
  const { rows, hint, summary, list, another, action } = sojuProgress(jobs, moves, networks, trackerWording)
  return (
    <SheetForm onSubmit={onDone} error={error} actions={<Button type="submit">{action}</Button>}>
      {summary && <p className="soju-summary" role="status">{summary}</p>}
      {hint && <p className="setup-hint">{hint}</p>}
      <ul className="soju-list" aria-label={list}>
        {rows.map((row) => (
          <li key={row.network} className="soju-choice">
            <div className="soju-progress">
              <span className="soju-name">{row.name}</span>
              <span className="soju-detail" data-failed={row.trouble ? "" : undefined}>{row.detail}</span>
              {row.notes.map((note) => <span key={note} className="soju-detail">{note}</span>)}
            </div>
            {row.retry && (
              <div className="soju-links">
                {row.get && (
                  <Button type="button" variant="link" className="h-auto p-0 font-normal" disabled={working}
                    aria-label={row.get + " · " + row.name} onClick={() => onRetry(row.network, false)}>
                    {row.get}
                  </Button>
                )}
                <Button type="button" variant="link" className="h-auto p-0 font-normal" disabled={working}
                  aria-label={row.retry + " · " + row.name} onClick={() => onRetry(row.network, row.moves)}>
                  {row.retry}
                </Button>
              </div>
            )}
          </li>
        ))}
      </ul>
      <Button type="button" variant="link" className="h-auto justify-self-start p-0 font-normal" disabled={working} onClick={onAnother}>
        {another}
      </Button>
    </SheetForm>
  )
}

type LoginProps = { login: SojuLogin; working: boolean; error: string | null; onChange: (login: SojuLogin) => void; onSubmit: () => void }

function SojuLoginForm({ login, onChange, working, error, onSubmit }: LoginProps) {
  const panel = sojuLogin(working, trackerWording)
  return (
    <SheetForm onSubmit={onSubmit} error={error} actions={<Button type="submit" disabled={panel.disabled}>{panel.action}</Button>}>
      <p className="setup-hint">{panel.hint}</p>
      {panel.fields.map((field) => field.kind === "check" ? (
        <Label key={field.key} className="form-check">
          <Checkbox checked={login[field.key]} disabled={panel.disabled} onCheckedChange={(checked) => onChange({ ...login, [field.key]: checked === true })} />
          <span>{field.label}</span>
        </Label>
      ) : (
        <SetupField key={field.key} field={field} value={login[field.key]} disabled={panel.disabled} onChange={(value) => onChange({ ...login, [field.key]: value })} />
      ))}
    </SheetForm>
  )
}
