import { useQuery } from "@tanstack/react-query"
import { Plus, Undo2, X } from "lucide-react"
import { useId, useState } from "react"

import { networkEditor } from "@/core/presentation"
import type { NetworkId, NetworkSettings } from "@/protocol"

import { Panel, SecretInput, SheetForm, TextInput, useLookups, useSession } from "../kit"
import { Button, Checkbox, Label } from "../primitives"

type Props = { readonly open: boolean; readonly network: NetworkId | null; readonly name: string; readonly onClose: () => void }

export function NetworkEditor({ open, network, name, onClose }: Props) {
  return (
    <Panel open={open} onClose={onClose} name="edit-network" title={networkEditor.title(name)}>
      <header className="sheet-head">
        <p className="sheet-title" aria-hidden>
          {networkEditor.title(name)}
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
    return <p className="search-message">{networkEditor.loading}</p>
  }
  if (settings.isError) {
    return (
      <div className="search-message" role="alert">
        <p>{settings.error.message}</p>
        <Button type="button" variant="outline" onClick={() => void settings.refetch()}>
          {networkEditor.retry}
        </Button>
      </div>
    )
  }
  return <EditForm settings={settings.data} onDone={onDone} />
}

function InviteInput({ masked, ...props }: { masked: boolean } & React.ComponentProps<typeof TextInput>) {
  return masked ? <SecretInput {...props} revealable={!!props.value} /> : <TextInput {...props} />
}

const named = "secret-"

function secretValue(draft: networkEditor.Draft, key: string): string {
  return (key.startsWith(named) ? networkEditor.namedSecret(draft, key.slice(named.length)) : draft[key as "accountPassword" | "serverPassword"]) ?? ""
}

function setSecret(draft: networkEditor.Draft, key: string, value: string | null): networkEditor.Draft {
  if (!key.startsWith(named)) return { ...draft, [key]: value }
  return { ...draft, secrets: { ...draft.secrets, [key.slice(named.length)]: value } }
}

type Saving = { readonly kind: "idle" } | { readonly kind: "saving" } | { readonly kind: "failed"; readonly reason: string }

function EditForm({ settings, onDone }: { settings: NetworkSettings; onDone: () => void }) {
  const session = useSession()
  const formId = useId()
  const [draft, setDraft] = useState(() => networkEditor.initial(settings))
  const [state, setState] = useState<Saving>({ kind: "idle" })
  const saving = state.kind === "saving"
  const panel = networkEditor.panel(settings, draft, saving)
  const { invites } = draft
  const update = (patch: Partial<networkEditor.Draft>) => setDraft({ ...draft, ...patch })

  const submit = async () => {
    if (saving) return
    if (panel.invalid) {
      setState({ kind: "failed", reason: panel.invalid.reason })
      return
    }
    setState({ kind: "saving" })
    try {
      await session.submitForm(session.editNetwork(settings.id, networkEditor.change(draft)))
      onDone()
    } catch (error) {
      setState({ kind: "failed", reason: error instanceof Error ? error.message : "The settings could not be saved." })
    }
  }

  return (
    <SheetForm
      onSubmit={() => void submit()}
      error={state.kind === "failed" ? state.reason : null}
      actions={<Button type="submit" disabled={saving}>{panel.action}</Button>}
    >
      <p className="setup-hint">{panel.hint}</p>
      {panel.fields.map((field) => {
        const { key, label } = field
        const id = `${formId}-${key}`
        switch (field.kind) {
          case "check":
            return (
              <Label key={key} className="form-check">
                <Checkbox checked={draft[field.key]} onCheckedChange={(checked) => update({ tls: checked === true })} />
                <span>{label}</span>
              </Label>
            )
          case "invites":
            return (
              <fieldset key={key} className="form-field invite-list">
                <legend>{label}</legend>
                <small>{field.hint}</small>
                {field.rows.map((row, i) => (
                  <div key={row.key} className="invite-row">
                    <InviteInput
                      masked={row.masked}
                      aria-label={row.label}
                      placeholder={row.placeholder}
                      value={invites[i]?.value ?? ""}
                      onChange={(event) => update({ invites: invites.map((item) => item.key === row.key ? { ...item, value: event.target.value } : item) })}
                    />
                    <Button type="button" variant="ghost" size="icon" aria-label={row.remove} onClick={() => update({ invites: invites.filter((item) => item.key !== row.key) })}>
                      <X aria-hidden />
                    </Button>
                  </div>
                ))}
                <Button
                  type="button" variant="link" className="h-auto justify-self-start p-0 font-normal has-[>svg]:px-0"
                  onClick={() => update({ invites: [...invites, { key: (invites.at(-1)?.key ?? -1) + 1, value: "" }] })}
                >
                  <Plus aria-hidden />
                  {field.add}
                </Button>
              </fieldset>
            )
          case "text":
          case "secret": {
            const value = field.kind === "secret" ? secretValue(draft, field.key) : draft[field.key]
            return (
              <div key={key} className={key.startsWith(named) ? "form-field invite-key" : "form-field"}>
                <Label htmlFor={id}>{label}</Label>
                {field.kind === "secret" ? (
                  <div className="secret-row">
                    <SecretInput
                      id={id} value={value} revealable={!!value} disabled={field.disabled} placeholder={field.placeholder}
                      onChange={(event) => setDraft(setSecret(draft, field.key, event.target.value))}
                    />
                    {field.toggle && (
                      <Button
                        type="button" variant="ghost" size="icon" aria-label={field.toggle} title={field.toggle}
                        onClick={() => setDraft(setSecret(draft, field.key, field.disabled ? "" : null))}
                      >
                        {field.disabled ? <Undo2 aria-hidden /> : <X aria-hidden />}
                      </Button>
                    )}
                  </div>
                ) : (
                  <TextInput
                    id={id} value={value} required={field.required} inputMode={key === "website" ? "url" : undefined}
                    placeholder={"placeholder" in field ? field.placeholder : undefined}
                    onChange={(event) => update({ [field.key]: event.target.value })}
                  />
                )}
                {"hint" in field && field.hint !== undefined && <small>{field.hint}</small>}
              </div>
            )
          }
        }
      })}
    </SheetForm>
  )
}
