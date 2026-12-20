import { useQuery } from "@tanstack/react-query"
import { ArrowDown, ArrowUp, Ellipsis, Plus, Undo2, X } from "lucide-react"
import { useId, useState } from "react"

import { layout, networkEditor } from "@/core/presentation"
import type { NetworkId, NetworkSettings } from "@/protocol"

import { CertificateNotice, Fingerprint, Panel, SecretInput, SheetForm, TextInput, useLookups, useMediaQuery, useSession, useSessionState } from "../kit"
import { Button, Checkbox, Label } from "../primitives"

type Props = { readonly open: boolean; readonly network: NetworkId | null; readonly name: string; readonly onClose: () => void }

export function NetworkEditor({ open, network, name, onClose }: Props) {
  if (!open || network === null) return null
  return <EditorBody key={network} network={network} name={name} onDone={onClose} />
}

function EditorPanel({ name, onClose, children }: { name: string; onClose: () => void; children: React.ReactNode }) {
  const confirming = useSessionState(state => state.autobrr?.kind === "save")
  if (confirming) return null
  return (
    <Panel open onClose={onClose} name="edit-network" title={networkEditor.title(name)}>
      <header className="sheet-head">
        <p className="sheet-title" aria-hidden>
          {networkEditor.title(name)}
        </p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" onClick={onClose}>
          <X aria-hidden />
        </Button>
      </header>
      {children}
    </Panel>
  )
}

function EditorBody({ network, name, onDone }: { network: NetworkId; name: string; onDone: () => void }) {
  const lookups = useLookups()
  const settings = useQuery({
    queryKey: ["network-settings", network],
    queryFn: ({ signal }) => lookups.networkSettings(network, signal),
    staleTime: 0,
    gcTime: 0,
    retry: false,
  })
  if (settings.isSuccess) return <EditForm settings={settings.data} name={name} onDone={onDone} />
  return (
    <EditorPanel name={name} onClose={onDone}>
      {settings.isPending ? <p className="search-message">{networkEditor.loading}</p> : (
        <div className="search-message" role="alert">
          <p>{settings.error.message}</p>
          <Button type="button" variant="outline" onClick={() => void settings.refetch()}>
            {networkEditor.retry}
          </Button>
        </div>
      )}
    </EditorPanel>
  )
}

function InviteInput({ masked, ...props }: { masked: boolean } & React.ComponentProps<typeof TextInput>) {
  return masked ? <SecretInput {...props} revealable={!!props.value} /> : <TextInput {...props} />
}

const named = "secret-"
const connect = "connect-"

function secretValue(draft: networkEditor.Draft, key: string): string {
  if (key.startsWith(connect)) return networkEditor.connectValue(draft, key.slice(connect.length)) ?? ""
  return (key.startsWith(named) ? networkEditor.namedSecret(draft, key.slice(named.length)) : draft[key as "accountPassword" | "serverPassword"]) ?? ""
}

function secretPatch(draft: networkEditor.Draft, key: string, value: string | null): Partial<networkEditor.Draft> {
  if (key.startsWith(connect)) return { connectSecrets: { ...draft.connectSecrets, [key.slice(connect.length)]: value } }
  if (!key.startsWith(named)) return { [key]: value }
  return { secrets: { ...draft.secrets, [key.slice(named.length)]: value } }
}

type Saving = { readonly kind: "idle" } | { readonly kind: "saving" } | { readonly kind: "failed"; readonly reason: string }

function EditForm({ settings, name, onDone }: { settings: NetworkSettings; name: string; onDone: () => void }) {
  const session = useSession()
  const formId = useId()
  const small = !useMediaQuery("(min-width: " + String(layout.split) + "rem)")
  const [options, setOptions] = useState<number | null>(null)
  const [draft, setDraft] = useState(() => networkEditor.initial(settings))
  const [state, setState] = useState<Saving>({ kind: "idle" })
  const saving = state.kind === "saving"
  const panel = networkEditor.panel(settings, draft, saving)
  const update = (patch: Partial<networkEditor.Draft>) => {
    let next = { ...draft, ...patch }
    for (const key of Object.keys(patch)) {
      const clear = panel.clears[key]
      if (clear) next = clear.startsWith(connect) ? { ...next, ...secretPatch(next, clear, "") } : { ...next, [clear]: false }
    }
    setDraft(next)
  }

  const submit = async () => {
    if (saving) return
    if (panel.invalid) {
      setState({ kind: "failed", reason: panel.invalid.reason })
      return
    }
    setState({ kind: "saving" })
    try {
      const saved = await session.submitForm(session.editNetwork(settings.id, networkEditor.change(draft)))
      if (saved) onDone()
      else setState({ kind: "idle" })
    } catch (error) {
      setState({ kind: "failed", reason: error instanceof Error ? error.message : "The settings could not be saved." })
    }
  }

  const form = (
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
              <div key={key} className={"attached" in field && field.attached ? "network-check invite-key" : "network-check"}>
                {field.key === "trustCertificate" && <div className="setup-hint mb-2 wrap-anywhere"><CertificateNotice text={field.hint} /></div>}
                <Label className="form-check">
                  <Checkbox checked={draft[field.key]} onCheckedChange={(checked) => update({ [field.key]: checked === true })} />
                  <span>{label}</span>
                </Label>
                {"hint" in field && field.key !== "trustCertificate" && <small>{field.hint}</small>}
              </div>
            )
          case "pin":
            return (
              <div key={key} className="min-w-0 text-sm">
                {field.title}
                <div className="flex items-center gap-2">
                  <Fingerprint value={label} />
                  <Button type="button" variant="ghost" size="icon" aria-label={field.remove}
                    onClick={() => update({ pins: draft.pins.filter(pin => pin !== label) })}><X aria-hidden /></Button>
                </div>
              </div>
            )
          case "invites":
          case "commands": {
            const items = draft[field.key]
            const replace = (next: networkEditor.CommandRow[]) => update({ [field.key]: next })
            const inputSpacing = (revealable: boolean) => {
              if (field.kind !== "commands") return undefined
              if (small) return "tracking-tight"
              if (items.length > 1) return revealable ? "pe-29" : "pe-20"
            }
            const move = (order: number[] | null) => {
              if (!order) return
              setOptions(null)
              replace(items.toSorted((a, b) => order.indexOf(a.key) - order.indexOf(b.key)))
            }
            return (
              <fieldset key={key} className="form-field invite-list">
                <legend>{label}</legend>
                <small>{field.hint}</small>
                {field.rows.map((row, i) => (
                  <div key={row.key} className="invite-row relative">
                    {"up" in row && items.length > 1 && (!small || options === row.key) && (
                      <div className={small ? "flex" : row.masked && items[i]?.value ? "absolute end-19 z-10 flex" : "absolute end-10 z-10 flex"}>
                        <Button type="button" variant="ghost" size="icon" aria-label={row.up.label} disabled={!row.up.order} onClick={() => move(row.up.order)}><ArrowUp aria-hidden /></Button>
                        <Button type="button" variant="ghost" size="icon" aria-label={row.down.label} disabled={!row.down.order} onClick={() => move(row.down.order)}><ArrowDown aria-hidden /></Button>
                      </div>
                    )}
                    <InviteInput
                      masked={row.masked}
                      className={inputSpacing(row.masked && !!items[i]?.value)}
                      aria-label={row.label}
                      placeholder={row.placeholder}
                      value={items[i]?.value ?? ""}
                      onPaste={(event) => {
                        if (field.kind === "commands" && /[\r\n]/.test(event.clipboardData.getData("text"))) {
                          event.preventDefault()
                          setState({ kind: "failed", reason: panel.pasteError })
                        }
                      }}
                      onChange={(event) => replace(items.map((item) => item.key === row.key ? { ...item, value: event.target.value } : item))}
                    />
                    {"options" in row && small && items.length > 1 && options !== row.key ? (
                      <Button type="button" variant="ghost" size="icon" aria-label={row.options} onClick={() => setOptions(row.key)}><Ellipsis aria-hidden /></Button>
                    ) : (
                      <Button type="button" variant="ghost" size="icon" aria-label={row.remove} onClick={() => { setOptions(null); replace(items.filter((item) => item.key !== row.key)) }}>
                        <X aria-hidden />
                      </Button>
                    )}
                  </div>
                ))}
                <Button
                  type="button" variant="link" className="h-auto justify-self-start p-0 font-normal has-[>svg]:px-0"
                  onClick={() => replace([...items, { key: Math.max(-1, ...items.map((item) => item.key)) + 1, value: "" }])}
                >
                  <Plus aria-hidden />
                  {field.add}
                </Button>
              </fieldset>
            )
          }
          case "text":
          case "secret": {
            const value = field.kind === "secret" ? secretValue(draft, field.key) : draft[field.key]
            return (
              <div key={key} className={key.startsWith(named) || key.startsWith(connect) ? "form-field invite-key" : "form-field"}>
                <Label htmlFor={id}>{label}</Label>
                {field.kind === "secret" ? (
                  <div className="secret-row">
                    <SecretInput
                      id={id} value={value} revealable={!!value} disabled={field.disabled} placeholder={field.placeholder}
                      onChange={(event) => update(secretPatch(draft, field.key, event.target.value))}
                    />
                    {field.toggle && (
                      <Button
                        type="button" variant="ghost" size="icon" aria-label={field.toggle} title={field.toggle}
                        onClick={() => {
                          if ("consent" in field && field.consent) update({ [field.consent]: field.disabled })
                          else update(secretPatch(draft, field.key, field.disabled ? "" : null))
                        }}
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
  return <EditorPanel name={name} onClose={onDone}>{form}</EditorPanel>
}
