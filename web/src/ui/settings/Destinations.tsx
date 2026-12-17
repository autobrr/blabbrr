import { Check, Plus } from "lucide-react"
import { useEffect, useRef, useState } from "react"

import { destinationChange, destinationPanel, type DestinationDraft } from "@/core/presentation"
import type { Destination } from "@/protocol"

import { useWork } from "../account"
import { SecretInput, TextInput, networkIcons, useSession, useSessionState } from "../kit"
import { Button, Checkbox, Label, ToggleGroup, ToggleGroupItem } from "../primitives"

type Action = { edit: DestinationDraft } | { remove: Destination }

export function Destinations() {
  const panel = destinationPanel(useSessionState(state => state.destinations))
  const [action, setAction] = useState<Action | null>(null)
  if (!panel) return null
  const initial = panel.forms[0]?.initial
  const editing = action && "edit" in action ? action.edit : null
  const title = editing?.saved ? panel.forms.find(item => item.id === editing.service)?.editTitle : panel.newTitle
  return (
    <section className={action ? "setting pb-0" : "setting"} aria-label={panel.title}>
      <h3>{editing && title ? title : panel.title}</h3>
      {action ? <Editor action={action} panel={panel} close={() => setAction(null)} /> : <>
        <p className="settings-hint">{panel.hint}</p>
        {panel.rows.map(({ draft, status, editable }) => {
          const saved = draft.saved
          if (!saved) return null
          return (
            <article className="network-card network-card-name gap-0 pt-1.5" key={saved.version.id} aria-label={saved.name}>
              <div className="flex items-center justify-between gap-3">
                <h3 className="min-w-0 wrap-anywhere">{saved.name}</h3>
                <div className="network-card-actions shrink-0">
                  {editable && <Button variant="ghost" size="sm" type="button" onClick={() => setAction({ edit: draft })}><networkIcons.edit aria-hidden />{panel.edit}</Button>}
                  <Button variant="ghost" size="sm" className="text-destructive" type="button" onClick={() => setAction({ remove: saved })}><networkIcons.remove aria-hidden />{panel.remove}</Button>
                </div>
              </div>
              <p className="min-w-0 wrap-anywhere">{status}</p>
            </article>
          )
        })}
        {panel.add && initial && <Button type="button" variant="outline" className="justify-self-start" onClick={() => setAction({ edit: initial })}><Plus aria-hidden />{panel.add}</Button>}
      </>}
    </section>
  )
}

function Choices({ label, value, options, disabled, choose }: {
  label: string; value: string; options: { id: string; label: string }[]; disabled: boolean; choose: (id: string) => void
}) {
  const compact = options.length >= 4
  return (
    <ToggleGroup type="single" variant="outline" className={compact ? "w-full max-sm:grid max-sm:grid-cols-2 max-sm:gap-y-1" : "w-full"} aria-label={label}
      value={value} disabled={disabled} onValueChange={id => { if (id) choose(id) }}>
      {options.map(({ id, label }) => (
        <ToggleGroupItem key={id} value={id} className={`min-h-9 min-w-0 flex-1 gap-2 px-3 data-[state=on]:pr-0 data-[state=on]:pl-6 ${compact ? "max-sm:even:rounded-r-md! max-sm:odd:rounded-l-md! max-sm:odd:border-l!" : ""}`}>
          {label}
          {id === value && <Check className="text-primary" aria-hidden />}
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )
}

function Editor({ action, panel, close }: { action: Action; panel: NonNullable<ReturnType<typeof destinationPanel>>; close: () => void }) {
  const session = useSession()
  const [draft, setDraft] = useState("edit" in action ? action.edit : null)
  const service = panel.forms.find(item => item.id === draft?.service)
  const form = useRef<HTMLFormElement>(null)
  useEffect(() => {
    form.current?.scrollIntoView({ block: "nearest" })
    form.current?.querySelector<HTMLElement>("input, button[type=button]")?.focus({ preventScroll: true })
  }, [])
  const [work, run] = useWork()
  const busy = work.kind === "checking"
  return (
    <form ref={form} className="grid gap-3" autoComplete="off" aria-busy={busy} onSubmit={event => {
      event.preventDefault()
      run(async () => {
        if ("remove" in action) await session.submitForm(session.removeDestination(action.remove.version))
        else if (draft && service) await session.submitForm(session.saveDestination(destinationChange(draft)))
        close()
      })
    }}>
      {"remove" in action && <p className="text-sm wrap-anywhere">{panel.confirm} <strong>{action.remove.name}</strong></p>}
      {draft && service && <>
        {!draft.saved && (panel.forms.length > 1 || service.note) && <div className="form-field">
          {panel.forms.length > 1 && <Choices
            label={panel.serviceLabel} value={service.id} options={panel.forms} disabled={busy} choose={id => {
              const next = panel.forms.find(item => item.id === id)
              if (next) setDraft({ ...next.initial, name: draft.name })
            }}
          />}
          {service.note && <small>{service.note}</small>}
        </div>}
        {service.fields.map(field => {
          const { id, label } = field
          if (field.choices) return <div key={id} className="form-field">
            <Label>{label}</Label>
            <Choices label={label} value={draft[id]} disabled={busy}
              options={Object.entries(field.choices).map(([id, label]) => ({ id, label }))}
              choose={value => setDraft({ ...draft, [id]: value })} />
          </div>
          const props = {
            id: "destination-" + id, value: draft[id],
            disabled: busy || (!!field.secret && draft.clear),
            onChange: (event: React.ChangeEvent<HTMLInputElement>) => setDraft({ ...draft, [id]: event.target.value }),
          }
          return (
            <div className="form-field" key={id}>
              <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                <Label htmlFor={props.id}>{label}</Label>
                {field.clear && draft.saved && draft.saved.credential !== "none" && <Label>
                  <Checkbox checked={draft.clear} disabled={busy} onCheckedChange={value => setDraft({ ...draft, clear: value === true, apiKey: "", accessKeyId: "", sessionToken: "" })} />
                  {service.clear}
                </Label>}
              </div>
              {field.secret
                ? <SecretInput {...props} revealable={false} placeholder={!draft.clear && draft.saved?.credential === "saved" ? service.placeholder : ""} />
                : <TextInput {...props} required={!field.optional} />}
              {field.hint && <small>{field.editHint && draft.saved ? field.editHint : field.hint}</small>}
            </div>
          )
        })}
        {service.resetHint && draft.saved && draft.saved.credential !== "none" && <div className="form-field">
          <Label>
            <Checkbox checked={draft.clear} disabled={busy} onCheckedChange={value => setDraft({ ...draft, clear: value === true })} />
            {service.clear}
          </Label>
          <small>{service.resetHint}</small>
        </div>}
      </>}
      <footer className="sheet-foot mt-1 px-0 pb-3">
        {work.kind === "refused" && <p className="form-error" role="alert" data-shown="">{work.reason}</p>}
        <div className="sheet-actions">
          <Button type="button" variant="outline" disabled={busy} onClick={close}>{panel.cancel}</Button>
          <Button type="submit" disabled={busy || (!!draft && !service)}>{draft ? panel.save : panel.remove}</Button>
        </div>
      </footer>
    </form>
  )
}
