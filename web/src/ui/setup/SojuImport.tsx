import { useState } from "react"

import { importedNetworks, initialSojuLogin, sojuLogin, sojuPicker } from "@/core/presentation"
import type { SojuLogin } from "@/core/transport"
import type { SojuNetwork } from "@/protocol"

import { SheetForm, useLookups, useSession } from "../kit"
import { Button, Checkbox, Label, toast } from "../primitives"
import { SetupField } from "./SetupField"

type Work = { readonly kind: "idle" } | { readonly kind: "working" } | { readonly kind: "failed"; readonly reason: string }

const idle: Work = { kind: "idle" }

function reasonOf(error: unknown, fallback: string): string {
  return error instanceof Error ? error.message : fallback
}

export function SojuImport({ onDone }: { onDone: () => void }) {
  const [login, setLogin] = useState<SojuLogin>(initialSojuLogin)
  const [found, setFound] = useState<readonly SojuNetwork[] | null>(null)
  if (found === null) {
    return <SojuLoginForm login={login} onChange={setLogin} onFound={setFound} />
  }
  return <SojuPicker login={login} networks={found} onBack={() => setFound(null)} onDone={onDone} />
}

type LoginProps = { readonly login: SojuLogin; readonly onChange: (login: SojuLogin) => void; readonly onFound: (networks: readonly SojuNetwork[]) => void }

function SojuLoginForm({ login, onChange, onFound }: LoginProps) {
  const lookups = useLookups()
  const [work, setWork] = useState<Work>(idle)

  const panel = sojuLogin(work.kind === "working")
  const find = async () => {
    if (panel.disabled) {
      return
    }
    setWork({ kind: "working" })
    try {
      onFound(await lookups.sojuNetworks(login))
    } catch (error) {
      setWork({ kind: "failed", reason: reasonOf(error, "blabbrr could not ask soju for its networks.") })
    }
  }

  return (
    <SheetForm
      onSubmit={() => void find()}
      error={work.kind === "failed" ? work.reason : null}
      actions={
        <Button type="submit" disabled={panel.disabled}>{panel.action}</Button>
      }
    >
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

type PickerProps = { readonly login: SojuLogin; readonly networks: readonly SojuNetwork[]; readonly onBack: () => void; readonly onDone: () => void }

function SojuPicker({ login, networks, onBack, onDone }: PickerProps) {
  const session = useSession()
  const [skipped, setSkipped] = useState<ReadonlySet<string>>(() => new Set())
  const [work, setWork] = useState<Work>(idle)
  const working = work.kind === "working"
  const { rows, names, hint, action, disabled, list, another } = sojuPicker(networks, login.username, skipped, working)

  const run = async () => {
    if (disabled) {
      return
    }
    setWork({ kind: "working" })
    try {
      const count = await session.submitForm(session.importSoju(login, names))
      toast(importedNetworks(count))
      onDone()
    } catch (error) {
      setWork({ kind: "failed", reason: reasonOf(error, "The networks could not be imported.") })
    }
  }

  const toggle = (name: string, on: boolean) => {
    const next = new Set(skipped)
    if (!on) {
      next.add(name)
    } else {
      next.delete(name)
    }
    setSkipped(next)
  }

  return (
    <SheetForm
      onSubmit={() => void run()}
      error={work.kind === "failed" ? work.reason : null}
      actions={
        <Button type="submit" disabled={disabled}>{action}</Button>
      }
    >
      <p className="setup-hint">{hint}</p>
      <ul className="soju-list" aria-label={list}>
        {rows.map((network) => (
          <li key={network.name}>
            <label className="soju-network" data-added={network.added ? "" : undefined}>
              <Checkbox checked={network.checked} disabled={working || network.added} onCheckedChange={(checked) => toggle(network.name, checked === true)} />
              <span className="soju-name">{network.name}</span>
              <span className="soju-detail">{network.host}</span>
              {network.detail && <span className="soju-detail">{network.detail}</span>}
            </label>
          </li>
        ))}
      </ul>
      <Button type="button" variant="link" className="h-auto justify-self-start p-0 font-normal" disabled={working} onClick={onBack}>
        {another}
      </Button>
    </SheetForm>
  )
}
