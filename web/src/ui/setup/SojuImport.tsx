import { useId, useState } from "react"

import type { SojuLogin } from "@/core/transport"
import type { SojuNetwork } from "@/protocol"

import { plural, SecretInput, SheetForm, TextInput, useLookups, useSession } from "../kit"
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
  const [picked, setPicked] = useState<ReadonlySet<string>>(() => new Set(networks.filter((network) => !network.added).map((network) => network.name)))
  const [work, setWork] = useState<Work>(idle)
  const fresh = networks.filter((network) => !network.added)

  const run = async () => {
    if (work.kind === "working" || picked.size === 0) {
      return
    }
    setWork({ kind: "working" })
    try {
      const count = await session.importSoju(login, [...picked])
      toast(`Imported ${plural(count, "network", "networks")}`)
      onDone()
    } catch (error) {
      setWork({ kind: "failed", reason: reasonOf(error, "The networks could not be imported.") })
    }
  }

  const toggle = (name: string, on: boolean) => {
    const next = new Set(picked)
    if (on) {
      next.add(name)
    } else {
      next.delete(name)
    }
    setPicked(next)
  }

  return (
    <SheetForm
      onSubmit={() => void run()}
      error={work.kind === "failed" ? work.reason : null}
      actions={
        <Button type="submit" disabled={work.kind === "working" || picked.size === 0}>
          {work.kind === "working" ? "Importing" : `Import ${plural(picked.size, "network", "networks")}`}
        </Button>
      }
    >
      <p className="setup-hint">
        {networks.length === 0
          ? "soju has no networks for this user yet."
          : fresh.length === 0
            ? "blabbrr already has every network that soju has."
            : `soju has ${plural(networks.length, "network", "networks")}. blabbrr signs in to each one you pick as ${login.username.trim()}/network@blabbrr.`}
      </p>
      <ul className="soju-list" aria-label="Networks in soju">
        {networks.map((network) => (
          <li key={network.name}>
            <label className="soju-network" data-added={network.added ? "" : undefined}>
              <Checkbox checked={network.added || picked.has(network.name)} disabled={network.added} onCheckedChange={(checked) => toggle(network.name, checked === true)} />
              <span className="soju-name">{network.name}</span>
              <span className="soju-detail">{network.host}</span>
              {network.added ? (
                <span className="soju-detail">Already in blabbrr</span>
              ) : (
                network.state !== "connected" && <span className="soju-detail">soju is not connected to it right now</span>
              )}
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
