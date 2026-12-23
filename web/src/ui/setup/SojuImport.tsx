import { directMove, importedNetworks, initialSojuLogin, sojuLogin, sojuPicker, trackerWording } from "@/core/presentation"
import type { SojuLogin } from "@/core/transport"
import type { SojuNetwork } from "@/protocol"

import { SheetForm, useLookups, useSession } from "../kit"
import { Button, Checkbox, Label, toast } from "../primitives"
import { DirectMove } from "./DirectMove"
import { SetupField } from "./SetupField"

type Work = { kind: "idle" | "working" | "checking" | "switching" } | { kind: "failed"; reason: string }
type Picker = { networks: readonly SojuNetwork[]; skipped: ReadonlySet<string>; draft?: directMove.Draft }
export type SojuState = { login: SojuLogin; work: Work; picker?: Picker }

const idle: Work = { kind: "idle" }
export function startSoju(): SojuState {
  return { login: initialSojuLogin, work: idle }
}

type Props = { state: SojuState; onChange: (state: SojuState) => void; onDone: () => void }

export function SojuImport({ state, onChange, onDone }: Props) {
  const session = useSession()
  const lookups = useLookups()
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

  if (!picker) {
    return <SojuLoginForm login={login} working={working} error={error}
      onChange={(login) => onChange({ login, work: idle })}
      onSubmit={() => void run("working", async () => {
        const networks = await lookups.sojuNetworks(login)
        onChange({ login, work: idle, picker: { networks, skipped: new Set() } })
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

  const { rows, names, hint, action, disabled, list, another } = sojuPicker(networks, login.username, skipped, working, trackerWording)
  const inspect = (id: string, name: string) => run("checking", async () => {
    const review = await lookups.reviewSoju(login, id, name)
    choose({ ...picker, draft: directMove.initial(review) })
  })
  const submit = () => {
    if (disabled) return
    void run("working", async () => {
      const count = await session.submitForm(session.importSoju(login, names))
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
    choose({ networks, skipped: next })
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
      <ul className="soju-list" aria-label={list}>
        {rows.map((network) => (
          <li key={network.id ?? network.name} className="soju-choice">
            <label className="soju-network" data-added={network.added ? "" : undefined}>
              <Checkbox checked={network.checked} disabled={working || network.added} onCheckedChange={(checked) => toggle(network.name, checked === true)} />
              <span className="soju-name">{network.name}</span>
              <span className="soju-detail">{network.host}</span>
              {network.detail && <span className="soju-detail">{network.detail}</span>}
            </label>
            {network.move && network.id && (
              <Button type="button" variant="link" className="soju-move h-auto p-0 font-normal" disabled={working}
                aria-label={network.move + " · " + network.name} onClick={() => void inspect(network.id ?? "", network.name)}>
                {network.move}
              </Button>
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
