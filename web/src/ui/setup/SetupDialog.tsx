import { useQuery } from "@tanstack/react-query"
import { ArrowLeft, X } from "lucide-react"
import { Fragment, useImperativeHandle, useLayoutEffect, useRef, useState, type Dispatch, type Ref, type SetStateAction } from "react"

import type { Preset } from "@/protocol"

import { checkedDay, Panel, SheetForm, useLookups, useSession } from "../kit"
import { Button, Checkbox, Label } from "../primitives"
import { directMove, networkSetup, trackerPanel, trackerWording, networkLabels } from "@/core/presentation"
import { SetupField } from "./SetupField"
import { SojuImport, startSoju, type SojuState } from "./SojuImport"
import { TrackerPicker } from "./TrackerPicker"

type View = { readonly kind: "catalog" } | { readonly kind: "preset"; readonly preset: Preset } | { readonly kind: "soju"; state: SojuState; attempt: symbol }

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

type Props = { readonly open: boolean; readonly onClose: () => void; readonly switching: Ref<boolean> }

export function SetupDialog({ open, onClose, switching }: Props) {
  const [view, setView] = useState<View>({ kind: "catalog" })
  if (!open && view.kind !== "catalog") setView({ kind: "catalog" })
  const saving = view.kind === "soju" && view.state.work.kind === "switching"
  useImperativeHandle(switching, () => saving, [saving])
  return (
    <Panel open={open} onClose={() => { if (!saving) onClose() }} name="setup" title={trackerPanel.title}>
      <SetupBody onDone={onClose} view={view} setView={setView} saving={saving} />
    </Panel>
  )
}

type BodyProps = { onDone: () => void; view: View; setView: Dispatch<SetStateAction<View>>; saving: boolean }

function SetupBody({ onDone, view, setView, saving }: BodyProps) {
  const session = useSession()
  const lookups = useLookups()
  const catalog = useQuery({ queryKey: ["presets"], queryFn: ({ signal }) => lookups.presets(signal), staleTime: Infinity, retry: false })

  const move = view.kind === "soju" ? view.state.picker?.draft : undefined
  const heading = move ? directMove.header(move) : null
  const back = useRef<HTMLButtonElement>(null)
  const stage = move?.fields["direct-stage"]
  useLayoutEffect(() => {
    if (stage) back.current?.focus({ preventScroll: true })
  }, [stage])

  const previous = () => {
    if (view.kind !== "soju" || !view.state.picker || !move || !heading) {
      setView({ kind: "catalog" })
      return
    }
    const { login, picker: { networks, skipped, history } } = view.state
    const picker = heading.previous ? { networks, skipped, history, draft: directMove.step(move, heading.previous) } : { networks, skipped, history }
    setView({ ...view, state: { login, picker, work: { kind: "idle" } } })
  }

  return (
    <>
      <header className="sheet-head">
        {view.kind !== "catalog" && (
          <Button type="button" variant="ghost" size="icon" ref={back}
            aria-label={heading ? directMove.backLabel(heading.previous) : trackerWording.back} disabled={saving} onClick={previous}>
            <ArrowLeft aria-hidden />
          </Button>
        )}
        <p className={heading ? "sheet-title min-w-0 truncate" : "sheet-title"} aria-hidden={!heading} aria-live={heading ? "polite" : undefined}>
          {heading?.title ?? viewTitle(view)}
        </p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" disabled={saving} onClick={onDone}>
          <X aria-hidden />
        </Button>
      </header>
      {view.kind === "preset" ? (
        <PresetForm preset={view.preset} onDone={onDone} />
      ) : view.kind === "soju" ? (
        <SojuImport state={view.state} onDone={onDone} onChange={(state) => {
          setView((current) => current.kind === "soju" && current.attempt === view.attempt ? { ...current, state } : current)
        }} />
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
            <Button type="button" variant="ghost" className="w-full justify-between" onClick={() => setView({ kind: "soju", state: startSoju(session.getState().sojuJobs), attempt: Symbol() })}>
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
  const [state, setState] = useState<{ kind: "idle" } | { kind: "saving" } | { kind: "failed"; reason: string } | { kind: "refused"; reason: string; field: HTMLElement | null }>({ kind: "idle" })
  const [more, setMore] = useState(false)
  const saving = state.kind === "saving"
  const panel = networkSetup.panel(draft, saving, checkedDay, trackerWording)
  const write = (key: string, value: string) => setDraft({ ...draft, fields: { ...draft.fields, [key]: value } })
  if (state.kind === "refused" && panel.invalid?.reason !== state.reason) setState({ kind: "idle" })
  useLayoutEffect(() => {
    if (state.kind !== "refused") return
    state.field?.focus()
    state.field?.scrollIntoView({ block: "nearest" })
  }, [state])
  const submit = (form: HTMLFormElement) => {
    if (saving) return
    if (panel.invalid) {
      const { field, reason } = panel.invalid
      setState({ kind: "refused", reason, field: form.querySelector<HTMLElement>(`[data-field="${field}"]`) })
      return
    }
    setState({ kind: "saving" })
    session.submitForm(session.addNetwork(networkSetup.request(draft)))
      .then(onDone, (error: unknown) => setState({ kind: "failed", reason: error instanceof Error ? error.message : "The network could not be added." }))
  }

  function input(field: networkSetup.Input) {
    const { key, link, parts } = field
    return (
      <SetupField key={key} field={field} value={draft.fields[key] ?? field.fallback} onChange={(value) => write(key, value)}>
        {link !== undefined && (
          <small>
            {networkLabels.find}{" "}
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
      </SetupField>
    )
  }

  function control(field: networkSetup.Control) {
    switch (field.kind) {
      case "input":
        return input(field)
      case "check":
        return (
          <Label key={field.key} className="form-check">
            <Checkbox data-field={field.key} checked={draft[field.key]} onCheckedChange={(value) => setDraft({ ...draft, [field.key]: value === true })} />
            <span>{field.label}</span>
          </Label>
        )
      case "invite":
        return (
          <fieldset key={field.key} className="form-field invite">
            <legend>{field.label}</legend>
            {field.hint !== undefined && <small>{field.hint}</small>}
            <p className="invite-preview">
              <span className="sr-only">{networkLabels.command}</span>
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
      error={state.kind === "failed" || state.kind === "refused" ? state.reason : null}
      actions={<Button type="submit" disabled={saving}>{panel.action}</Button>}
    >
      <p className="setup-hint">{panel.hint}</p>
      {panel.main.map(control)}
      <details open={more || panel.keepOpen} onToggle={(event) => setMore(event.currentTarget.open)}>
        <summary aria-disabled={panel.keepOpen || undefined} onClick={(event) => { if (panel.keepOpen) event.preventDefault() }}>
          {panel.summary}
        </summary>
        {panel.more.map(control)}
      </details>
    </SheetForm>
  )
}

function pageName(address: string): string {
  return URL.canParse(address) ? new URL(address).host : address
}
