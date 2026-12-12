import { useId, useState } from "react"

import { importedNetworks, sojuPicker } from "@/core/presentation"
import type { SojuLogin } from "@/core/transport"
import type { SojuNetwork } from "@/protocol"

import { SecretInput, SheetForm, TextInput, useLookups, useSession } from "../kit"
import { Button, Checkbox, Label, toast } from "../primitives"

type Work = { readonly kind: "idle" } | { readonly kind: "working" } | { readonly kind: "failed"; readonly reason: string }

const idle: Work = { kind: "idle" }

function reasonOf(error: unknown, fallback: string): string {
  return error instanceof Error ? error.message : fallback
}

export function SojuImport({ onDone }: { onDone: () => void }) {
  const [login, setLogin] = useState<SojuLogin>({ address: "", tls: true, username: "", password: "" })
  const [found, setFound] = useState<readonly SojuNetwork[] | null>(null)
  if (found === null) {
    return <SojuLoginForm login={login} onChange={setLogin} onFound={setFound} />
  }
  return <SojuPicker login={login} networks={found} onBack={() => setFound(null)} onDone={onDone} />
}

type LoginProps = { readonly login: SojuLogin; readonly onChange: (login: SojuLogin) => void; readonly onFound: (networks: readonly SojuNetwork[]) => void }

function SojuLoginForm({ login, onChange, onFound }: LoginProps) {
  const lookups = useLookups()
  const formId = useId()
  const [work, setWork] = useState<Work>(idle)

  const find = async () => {
    if (work.kind === "working") {
      return
    }
    setWork({ kind: "working" })
    try {
      onFound(await lookups.sojuNetworks({ ...login, address: login.address.trim(), username: login.username.trim() }))
    } catch (error) {
      setWork({ kind: "failed", reason: reasonOf(error, "blabbrr could not ask soju for its networks.") })
    }
  }

  return (
    <SheetForm
      onSubmit={() => void find()}
      error={work.kind === "failed" ? work.reason : null}
      actions={
        <Button type="submit" disabled={work.kind === "working"}>
          {work.kind === "working" ? "Asking soju" : "Find networks"}
        </Button>
      }
    >
      <p className="setup-hint">blabbrr signs in to each network through soju, so the channels and the history stay in soju.</p>
      <div className="form-field">
        <Label htmlFor={`${formId}-host`}>Server</Label>
        <TextInput id={`${formId}-host`} value={login.address} required placeholder="soju.example.org:6697" onChange={(event) => onChange({ ...login, address: event.target.value })} />
        <small>The address and port that soju listens on.</small>
      </div>
      <Label className="form-check">
        <Checkbox checked={login.tls} onCheckedChange={(checked) => onChange({ ...login, tls: checked === true })} />
        <span>Use an encrypted connection (TLS)</span>
      </Label>
      <div className="form-field">
        <Label htmlFor={`${formId}-who`}>Username</Label>
        <TextInput id={`${formId}-who`} value={login.username} required onChange={(event) => onChange({ ...login, username: event.target.value })} />
        <small>Your soju username alone, without a network after it.</small>
      </div>
      <div className="form-field">
        <Label htmlFor={`${formId}-s1`}>Password</Label>
        <SecretInput id={`${formId}-s1`} value={login.password} required onChange={(event) => onChange({ ...login, password: event.target.value })} />
      </div>
    </SheetForm>
  )
}

type PickerProps = { readonly login: SojuLogin; readonly networks: readonly SojuNetwork[]; readonly onBack: () => void; readonly onDone: () => void }

function SojuPicker({ login, networks, onBack, onDone }: PickerProps) {
  const session = useSession()
  const [skipped, setSkipped] = useState<ReadonlySet<string>>(() => new Set())
  const [work, setWork] = useState<Work>(idle)
  const { rows, names, hint, action } = sojuPicker(networks, login.username, skipped)

  const run = async () => {
    if (work.kind === "working" || names.length === 0) {
      return
    }
    setWork({ kind: "working" })
    try {
      const count = await session.importSoju(login, names)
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
        <Button type="submit" disabled={work.kind === "working" || names.length === 0}>
          {work.kind === "working" ? "Importing" : action}
        </Button>
      }
    >
      <p className="setup-hint">{hint}</p>
      <ul className="soju-list" aria-label="Networks in soju">
        {rows.map((network) => (
          <li key={network.name}>
            <label className="soju-network" data-added={network.added ? "" : undefined}>
              <Checkbox checked={network.checked} disabled={network.added} onCheckedChange={(checked) => toggle(network.name, checked === true)} />
              <span className="soju-name">{network.name}</span>
              <span className="soju-detail">{network.host}</span>
              {network.detail && <span className="soju-detail">{network.detail}</span>}
            </label>
          </li>
        ))}
      </ul>
      <Button type="button" variant="link" className="h-auto justify-self-start p-0 font-normal" onClick={onBack}>
        Use another soju login
      </Button>
    </SheetForm>
  )
}
