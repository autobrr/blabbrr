import { useQuery } from "@tanstack/react-query"
import { Plus, X } from "lucide-react"
import { useId, useState } from "react"

import type { NetworkEdit } from "@/core/transport"
import type { NetworkId, NetworkSettings } from "@/protocol"

import { Panel, SecretInput, SheetForm, TextInput, useLookups, useSession } from "../kit"
import { Button, Checkbox, Label } from "../primitives"

type Props = { readonly open: boolean; readonly network: NetworkId | null; readonly name: string; readonly onClose: () => void }

export function NetworkEditor({ open, network, name, onClose }: Props) {
  return (
    <Panel open={open} onClose={onClose} name="edit-network" title={`Edit ${name}`} phone="drawer">
      <header className="sheet-head">
        <p className="sheet-title" aria-hidden>
          Edit {name}
        </p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" onClick={onClose}>
          <X aria-hidden />
        </Button>
      </header>
      {network !== null && <EditorBody key={network} network={network} onDone={onClose} />}
    </Panel>
  )
}

function EditorBody({ network, onDone }: { network: NetworkId; onDone: () => void }) {
  const lookups = useLookups()
  const settings = useQuery({
    queryKey: ["network-settings", network],
    queryFn: ({ signal }) => lookups.networkSettings(network, signal),
    staleTime: 0,
    gcTime: 0,
    retry: false,
  })
  if (settings.isPending) {
    return <p className="search-message">Loading the settings</p>
  }
  if (settings.isError) {
    return (
      <div className="search-message" role="alert">
        <p>{settings.error.message}</p>
        <Button type="button" variant="outline" onClick={() => void settings.refetch()}>
          Try again
        </Button>
      </div>
    )
  }
  return <EditForm settings={settings.data} onDone={onDone} />
}

type Saved = { readonly saved: boolean; readonly value: string; readonly forget: boolean }
type Invite = { readonly key: number; readonly value: string }
type Saving = { readonly kind: "idle" } | { readonly kind: "saving" } | { readonly kind: "failed"; readonly reason: string }

function sentSecret(secret: Saved): string | undefined {
  if (secret.forget) {
    return ""
  }
  return secret.value === "" ? undefined : secret.value
}

function EditForm({ settings, onDone }: { settings: NetworkSettings; onDone: () => void }) {
  const session = useSession()
  const formId = useId()
  const [address, setAddress] = useState(settings.address)
  const [tls, setTls] = useState(settings.tls)
  const [nick, setNick] = useState(settings.nick)
  const [account, setAccount] = useState(settings.account)
  const [accountPassword, setAccountPassword] = useState<Saved>({ saved: settings.hasAccountPassword, value: "", forget: false })
  const [serverPassword, setServerPassword] = useState<Saved>({ saved: settings.hasServerPassword, value: "", forget: false })
  const [invites, setInvites] = useState<Invite[]>(settings.inviteCommands.map((value, key) => ({ key, value })))
  const [website, setWebsite] = useState(settings.website)
  const [state, setState] = useState<Saving>({ kind: "idle" })
  const sentInvites = invites.map((invite) => invite.value.trim()).filter((value) => value !== "")
  const reconnects =
    address.trim() !== settings.address ||
    tls !== settings.tls ||
    nick.trim() !== settings.nick ||
    account.trim() !== settings.account ||
    sentSecret(accountPassword) !== undefined ||
    sentSecret(serverPassword) !== undefined ||
    sentInvites.join("\n") !== settings.inviteCommands.join("\n")

  const submit = async () => {
    if (state.kind === "saving") {
      return
    }
    const edit: NetworkEdit = {
      address: address.trim(),
      tls,
      nick: nick.trim(),
      account: account.trim(),
      accountPassword: sentSecret(accountPassword),
      serverPassword: sentSecret(serverPassword),
      inviteCommands: sentInvites,
      website: website.trim(),
    }
    setState({ kind: "saving" })
    try {
      await session.editNetwork(settings.id, edit)
      onDone()
    } catch (error) {
      setState({ kind: "failed", reason: error instanceof Error ? error.message : "The settings could not be saved." })
    }
  }

  const nextKey = invites.reduce((highest, invite) => Math.max(highest, invite.key), -1) + 1

  return (
    <SheetForm
      onSubmit={() => void submit()}
      error={state.kind === "failed" ? state.reason : null}
      actions={
        <Button type="submit" disabled={state.kind === "saving"}>
          {state.kind === "saving" ? "Saving" : reconnects && settings.connected ? "Save and reconnect" : "Save"}
        </Button>
      }
    >
      <p className="setup-hint">blabbrr reconnects only when you change how it signs in. Channels stay as they are.</p>
      <div className="form-field">
        <Label htmlFor={`${formId}-host`}>Server</Label>
        <TextInput id={`${formId}-host`} value={address} required onChange={(event) => setAddress(event.target.value)} />
        <small>The address and port, like irc.example.org:6697.</small>
      </div>
      <Label className="form-check">
        <Checkbox checked={tls} onCheckedChange={(checked) => setTls(checked === true)} />
        <span>Use an encrypted connection (TLS)</span>
      </Label>
      <div className="form-field">
        <Label htmlFor={`${formId}-nick`}>Nick</Label>
        <TextInput id={`${formId}-nick`} value={nick} required onChange={(event) => setNick(event.target.value)} />
      </div>
      <div className="form-field">
        <Label htmlFor={`${formId}-sasl`}>Account</Label>
        <TextInput id={`${formId}-sasl`} value={account} onChange={(event) => setAccount(event.target.value)} />
        <small>Leave it empty when the network has no accounts.</small>
      </div>
      <SavedSecretField id={`${formId}-s1`} label="Account password" secret={accountPassword} onChange={setAccountPassword} />
      <SavedSecretField id={`${formId}-s2`} label="Server password" help="Only a few networks ask for one." secret={serverPassword} onChange={setServerPassword} />
      <fieldset className="form-field invite-list">
        <legend>Invite commands</legend>
        <small>blabbrr sends each one after it signs in: the bot's nick, then the message.</small>
        {invites.map((invite, index) => (
          <div key={invite.key} className="invite-row">
            <SecretInput
              aria-label={`Invite command ${index + 1}`}
              value={invite.value}
              onChange={(event) => setInvites(invites.map((entry) => (entry.key === invite.key ? { key: entry.key, value: event.target.value } : entry)))}
            />
            <Button type="button" variant="ghost" size="icon" aria-label={`Remove invite command ${index + 1}`} onClick={() => setInvites(invites.filter((entry) => entry.key !== invite.key))}>
              <X aria-hidden />
            </Button>
          </div>
        ))}
        <Button type="button" variant="link" className="h-auto justify-self-start p-0 font-normal has-[>svg]:px-0" onClick={() => setInvites([...invites, { key: nextKey, value: "" }])}>
          <Plus aria-hidden />
          Add an invite command
        </Button>
      </fieldset>
      <div className="form-field">
        <Label htmlFor={`${formId}-site`}>Website</Label>
        <TextInput
          id={`${formId}-site`}
          value={website}
          inputMode="url"
          autoCapitalize="none"
          spellCheck={false}
          placeholder={settings.guessedWebsite === "" ? "tracker.example" : settings.guessedWebsite}
          onChange={(event) => setWebsite(event.target.value)}
        />
        <small>
          {settings.guessedWebsite === ""
            ? "Its icon shows beside the network’s name. blabbrr could not tell the site from the server, so add it here."
            : `Its icon shows beside the network’s name. Leave it empty to use ${settings.guessedWebsite}.`}
        </small>
      </div>
    </SheetForm>
  )
}

type SecretFieldProps = {
  readonly id: string
  readonly label: string
  readonly help?: string
  readonly secret: Saved
  readonly onChange: (secret: Saved) => void
}

function SavedSecretField({ id, label, help, secret, onChange }: SecretFieldProps) {
  const placeholder = secret.forget ? "Removed when you save" : secret.saved ? "Saved. Type a new one to change it." : undefined
  return (
    <div className="form-field">
      <Label htmlFor={id}>{label}</Label>
      <SecretInput id={id} value={secret.value} disabled={secret.forget} placeholder={placeholder} onChange={(event) => onChange({ ...secret, value: event.target.value })} />
      {help !== undefined && <small>{help}</small>}
      {secret.saved && (
        <Button type="button" variant="link" className="h-auto justify-self-start p-0 font-normal" onClick={() => onChange({ ...secret, value: "", forget: !secret.forget })}>
          {secret.forget ? "Keep the saved one" : "Remove the saved one"}
        </Button>
      )}
    </div>
  )
}
