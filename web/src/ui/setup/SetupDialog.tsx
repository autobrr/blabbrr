import { useQuery } from "@tanstack/react-query"
import { ArrowLeft, X } from "lucide-react"
import { Fragment, useId, useState } from "react"

import type { Preset } from "@/protocol"

import { Panel, SecretInput, SheetForm, TextInput, useLookups, useSession } from "../kit"
import { Button, Checkbox, Label } from "../primitives"
import { networkSetup, trackerPanel } from "@/core/presentation"
import { SojuImport } from "./SojuImport"
import { TrackerPicker } from "./TrackerPicker"

type View = { readonly kind: "catalog" } | { readonly kind: "preset"; readonly preset: Preset } | { readonly kind: "soju" }

function viewTitle(view: View): string {
  switch (view.kind) {
    case "catalog":
      return trackerPanel.title
    case "soju":
      return trackerPanel.soju
    case "preset":
      return networkSetup.title(view.preset)
  }
}

type Props = { readonly open: boolean; readonly onClose: () => void }

export function SetupDialog({ open, onClose }: Props) {
  return (
    <Panel open={open} onClose={onClose} name="setup" title={trackerPanel.title}>
      <SetupBody onDone={onClose} />
    </Panel>
  )
}

function SetupBody({ onDone }: { onDone: () => void }) {
  const lookups = useLookups()
  const [view, setView] = useState<View>({ kind: "catalog" })
  const catalog = useQuery({ queryKey: ["presets"], queryFn: ({ signal }) => lookups.presets(signal), staleTime: Infinity, retry: false })

  return (
    <>
      <header className="sheet-head">
        {view.kind !== "catalog" && (
          <Button type="button" variant="ghost" size="icon" aria-label={networkSetup.back} onClick={() => setView({ kind: "catalog" })}>
            <ArrowLeft aria-hidden />
          </Button>
        )}
        <p className="sheet-title" aria-hidden>
          {viewTitle(view)}
        </p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" onClick={onDone}>
          <X aria-hidden />
        </Button>
      </header>
      {view.kind === "preset" ? (
        <PresetForm preset={view.preset} onDone={onDone} />
      ) : view.kind === "soju" ? (
        <SojuImport onDone={onDone} />
      ) : catalog.isPending ? (
        <p className="search-message">{trackerPanel.loading}</p>
      ) : catalog.isError ? (
        <div className="search-message" role="alert">
          <p>{trackerPanel.error}</p>
          <Button type="button" variant="outline" onClick={() => void catalog.refetch()}>
            {trackerPanel.retry}
          </Button>
        </div>
      ) : (
        <>
          <TrackerPicker trackers={catalog.data.presets} onPick={(preset) => setView({ kind: "preset", preset })} />
          <div className="sheet-bar">
            <Button type="button" variant="ghost" className="w-full justify-between" onClick={() => setView({ kind: "preset", preset: catalog.data.custom })}>
              {catalog.data.custom.name}
              <span className="text-xs font-normal text-muted-foreground">{catalog.data.custom.network}</span>
            </Button>
            <Button type="button" variant="ghost" className="w-full justify-between" onClick={() => setView({ kind: "soju" })}>
              {trackerPanel.soju}
              <span className="text-xs font-normal text-muted-foreground">{trackerPanel.detail}</span>
            </Button>
          </div>
        </>
      )}
    </>
  )
}

function PresetForm({ preset, onDone }: { preset: Preset; onDone: () => void }) {
  const session = useSession()
  const [draft, setDraft] = useState(() => networkSetup.initial(preset))
  const [state, setState] = useState<{ kind: "idle" } | { kind: "saving" } | { kind: "failed"; reason: string }>({ kind: "idle" })
  const formId = useId()
  const saving = state.kind === "saving"
  const panel = networkSetup.panel(draft, saving, checkedDay)
  const write = (key: string, value: string) => setDraft({ ...draft, fields: { ...draft.fields, [key]: value } })
  const submit = () => {
    if (saving) return
    setState({ kind: "saving" })
    session.addNetwork(networkSetup.request(draft))
      .then(onDone, (error: unknown) => setState({ kind: "failed", reason: error instanceof Error ? error.message : "The network could not be added." }))
  }

  function input(field: networkSetup.Input) {
    const { key, label, required, placeholder, link, hint, parts } = field
    const id = formId + "-" + key
    const Component = field.secret ? SecretInput : TextInput
    return (
      <div key={key} className="form-field">
        <Label htmlFor={id}>{label}</Label>
        <Component id={id} required={required} placeholder={placeholder} value={draft.fields[key] ?? field.fallback} onChange={(event) => write(key, event.target.value)} />
        {hint !== undefined && <small>{hint}</small>}
        {link !== undefined && (
          <small>
            Find it on{" "}
            <a href={link} target="_blank" rel="noreferrer">{pageName(link)}</a>.
          </small>
        )}
        {parts && (
          <Button type="button" variant="link" className="h-auto justify-self-start p-0 font-normal" onClick={() => {
            const fields = Object.fromEntries(Object.entries(draft.fields).filter(([name]) => name !== key))
            setDraft({ ...draft, fields })
          }}>
            {parts}
          </Button>
        )}
      </div>
    )
  }

  function control(field: networkSetup.Control) {
    switch (field.kind) {
      case "input":
        return input(field)
      case "check":
        return (
          <Label key={field.key} className="form-check">
            <Checkbox checked={draft[field.key]} onCheckedChange={(value) => setDraft({ ...draft, [field.key]: value === true })} />
            <span>{field.label}</span>
          </Label>
        )
      case "invite":
        return (
          <fieldset key={field.key} className="form-field invite">
            <legend>{field.label}</legend>
            {field.hint !== undefined && <small>{field.hint}</small>}
            <p className="invite-preview">
              <span className="sr-only">The command: </span>
              <code>
                {field.preview.map((segment, i) => (
                  <Fragment key={i}>
                    {segment.marked ? <mark data-empty={segment.empty ? "" : undefined}>{segment.text}</mark> : segment.text}
                  </Fragment>
                ))}
              </code>
            </p>
            {field.inputs.map(input)}
            <Button type="button" variant="link" className="h-auto justify-self-start p-0 font-normal" onClick={() => {
              const command = networkSetup.startWhole(draft, field.key)
              write(command.key, command.value)
            }}>
              {field.whole}
            </Button>
          </fieldset>
        )
    }
  }

  return (
    <SheetForm
      onSubmit={submit}
      error={state.kind === "failed" ? state.reason : null}
      actions={<Button type="submit" disabled={saving}>{panel.action}</Button>}
    >
      <p className="setup-hint">{panel.hint}</p>
      {panel.main.map(control)}
      <details>
        <summary>{panel.summary}</summary>
        {panel.more.map(control)}
      </details>
    </SheetForm>
  )
}

function pageName(address: string): string {
  return URL.canParse(address) ? new URL(address).host : address
}

function checkedDay(day: string): string {
  const date = new Date(`${day}T12:00:00`)
  return Number.isNaN(date.getTime()) ? day : date.toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" })
}
