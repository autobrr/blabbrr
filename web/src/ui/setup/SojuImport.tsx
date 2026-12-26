import { directMove, importedNetworks, initialSojuLogin, sojuLogin, sojuPicker, sojuProgress, startsWithProgress, trackerWording } from "@/core/presentation"
import type { SojuLogin } from "@/core/transport"
import type { SojuJob, SojuNetwork } from "@/protocol"

import { SheetForm, useLookups, useSession, useSessionState } from "../kit"
import { Button, Checkbox, Label, toast } from "../primitives"
import { DirectMove } from "./DirectMove"
import { SetupField } from "./SetupField"

type Work = { kind: "idle" | "working" | "checking" | "switching" } | { kind: "failed"; reason: string }
type Picker = { networks: readonly SojuNetwork[]; skipped: ReadonlySet<string>; history: boolean; draft?: directMove.Draft }
export type SojuState = { login: SojuLogin; work: Work; picker?: Picker; progress?: true }

const idle: Work = { kind: "idle" }
export function startSoju(jobs: ReadonlyMap<number, SojuJob>): SojuState {
  const start: SojuState = { login: initialSojuLogin, work: idle }
  return startsWithProgress(jobs) ? { ...start, progress: true } : start
}

type Props = { state: SojuState; onChange: (state: SojuState) => void; onDone: () => void }

export function SojuImport({ state, onChange, onDone }: Props) {
  const session = useSession()
  const lookups = useLookups()
  const jobs = useSessionState((state) => state.sojuJobs)
  const supported = useSessionState((state) => state.support["soju-history"])
  const { login, picker, work } = state
  const working = work.kind !== "idle" && work.kind !== "failed"
  const error = work.kind === "failed" ? work.reason : null

  const run = async (kind: "working" | "checking" | "switching", perform: () => Promise<void>) => {
    if (working) return
    onChange({ ...state, work: { kind } })
    try {
      await perform()
    } catch (reason) {
      onChange({ ...state, work: { kind: "failed", reason: reason instanceof Error ? reason.message : "Check the connection and try again." } })
    }
  }

  const getOldMessages = (network: number) => run("working", async () => {
    await session.submitForm(session.bringOldMessages(network))
    onChange({ login, work: idle, progress: true })
  })

  if (state.progress) {
    return <SojuProgress jobs={jobs} working={working} error={error} onRetry={(network) => void getOldMessages(network)}
      onAnother={() => onChange({ login, work: idle })} onDone={onDone} />
  }

  if (!picker) {
    return <SojuLoginForm login={login} working={working} error={error}
      onChange={(login) => onChange({ login, work: idle })}
      onSubmit={() => void run("working", async () => {
        const networks = await lookups.sojuNetworks(login)
        onChange({ login, work: idle, picker: { networks, skipped: new Set(), history: true } })
      })} />
  }

  const { draft, networks, skipped } = picker
  const choose = (picker: Picker) => onChange({ login, work: idle, picker })
  if (draft) {
    return <DirectMove draft={draft} working={working} error={error}
      onChange={(draft) => choose({ ...picker, draft })}
      onSubmit={() => void run("switching", async () => {
        const result = await directMove.submit(draft, body => session.submitForm(session.moveSoju(body)))
        if (result.draft) {
          choose({ ...picker, draft: result.draft })
          return
        }
        toast(result.note)
        onDone()
      })} />
  }

  const { rows, names, hint, history, action, disabled, list, another } = sojuPicker(networks, login.username, skipped, working, trackerWording, supported ? jobs : null)
  const inspect = (id: string, name: string) => run("checking", async () => {
    const review = await lookups.reviewSoju(login, id, name)
    choose({ ...picker, draft: directMove.initial(review) })
  })
  const submit = () => {
    if (disabled) return
    void run("working", async () => {
      const old = history !== null && picker.history
      const count = await session.submitForm(session.importSoju(login, names, old || undefined))
      if (old) {
        onChange({ login, work: idle, progress: true })
        return
      }
      toast(importedNetworks(count))
      onDone()
    })
  }
  const toggle = (name: string, on: boolean) => {
    const next = new Set(skipped)
    if (!on) {
      next.add(name)
    } else {
      next.delete(name)
    }
    choose({ ...picker, skipped: next })
  }

  return (
    <SheetForm
      onSubmit={submit}
      error={error}
      actions={
        <Button type="submit" disabled={disabled}>{work.kind === "checking" ? "Checking network…" : action}</Button>
      }
    >
      <p className="setup-hint">{hint}</p>
      {history && (
        <div className="soju-history">
          <Label className="form-check">
            <Checkbox checked={picker.history} disabled={working} aria-describedby="soju-history" onCheckedChange={(checked) => choose({ ...picker, history: checked === true })} />
            <span>{history.label}</span>
          </Label>
          <small id="soju-history">{history.hint}</small>
        </div>
      )}
      <ul className="soju-list" aria-label={list}>
        {rows.map((network) => (
          <li key={network.id ?? network.name} className="soju-choice">
            <label className="soju-network" data-added={network.added ? "" : undefined}>
              <Checkbox checked={network.checked} disabled={working || network.added} onCheckedChange={(checked) => toggle(network.name, checked === true)} />
              <span className="soju-name">{network.name}</span>
              <span className="soju-detail">{network.host}</span>
              {network.detail && <span className="soju-detail">{network.detail}</span>}
            </label>
            {(network.get || network.move) && (
              <div className="soju-links">
                {network.get && network.network && (
                  <Button type="button" variant="link" className="h-auto p-0 font-normal" disabled={working}
                    aria-label={network.get + " · " + network.name} onClick={() => void getOldMessages(network.network ?? 0)}>
                    {network.get}
                  </Button>
                )}
                {network.move && network.id && (
                  <Button type="button" variant="link" className="h-auto p-0 font-normal" disabled={working}
                    aria-label={network.move + " · " + network.name} onClick={() => void inspect(network.id ?? "", network.name)}>
                    {network.move}
                  </Button>
                )}
              </div>
            )}
          </li>
        ))}
      </ul>
      <Button type="button" variant="link" className="h-auto justify-self-start p-0 font-normal" disabled={working} onClick={() => onChange({ login, work: idle })}>
        {another}
      </Button>
    </SheetForm>
  )
}

type ProgressProps = {
  jobs: ReadonlyMap<number, SojuJob>; working: boolean; error: string | null
  onRetry: (network: number) => void; onAnother: () => void; onDone: () => void
}

function SojuProgress({ jobs, working, error, onRetry, onAnother, onDone }: ProgressProps) {
  const networks = useSessionState((state) => state.networks)
  const { rows, hint, list, another, action } = sojuProgress(jobs, networks, trackerWording)
  return (
    <SheetForm onSubmit={onDone} error={error} actions={<Button type="submit">{action}</Button>}>
      {hint && <p className="setup-hint">{hint}</p>}
      <ul className="soju-list" aria-label={list}>
        {rows.map((row) => (
          <li key={row.network} className="soju-choice">
            <div className="soju-progress">
              <span className="soju-name">{row.name}</span>
              <span className="soju-detail" data-failed={row.retry ? "" : undefined}>{row.detail}</span>
              {row.note && <span className="soju-detail">{row.note}</span>}
            </div>
            {row.retry && (
              <div className="soju-links">
                <Button type="button" variant="link" className="h-auto p-0 font-normal" disabled={working}
                  aria-label={row.retry + " · " + row.name} onClick={() => onRetry(row.network)}>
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
