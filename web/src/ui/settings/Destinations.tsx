import { Plus } from "lucide-react"
import { useEffect, useRef, useState } from "react"

import { destinationChange, destinationPanel, type DestinationDraft } from "@/core/presentation"
import type { Destination } from "@/protocol"

import { useWork } from "../account"
import { SecretInput, TextInput, networkIcons, useSession, useSessionState } from "../kit"
import { Button, Checkbox, Label } from "../primitives"

type Action = { edit: DestinationDraft } | { remove: Destination }

export function Destinations() {
  const panel = destinationPanel(useSessionState(state => state.destinations))
  const [action, setAction] = useState<Action | null>(null)
  if (!panel) return null
  return (
    <section className={action ? "setting pb-0" : "setting"} aria-label={panel.title}>
      <h3>{action && "edit" in action ? action.edit.saved ? panel.editTitle : panel.newTitle : panel.title}</h3>
      {action ? <Editor action={action} panel={panel} close={() => setAction(null)} /> : <>
        <p className="settings-hint">{panel.hint}</p>
        {panel.rows.map(({ draft, status, ready }) => {
          const saved = draft.saved
          if (!saved) return null
          return (
            <article className="network-card" key={saved.version.id} aria-label={saved.name}>
              <div className="network-card-name min-w-0 wrap-anywhere">
                <h3>{saved.name}</h3>
                <p><span className="phase-dot" data-dot={ready ? "none" : "off"} aria-hidden /><span className="min-w-0 wrap-anywhere">{status}</span></p>
              </div>
              <div className="network-card-actions">
                {saved.allowed && <Button variant="ghost" size="sm" type="button" onClick={() => setAction({ edit: draft })}><networkIcons.edit aria-hidden />{panel.edit}</Button>}
                <Button variant="ghost" size="sm" className="text-destructive" type="button" onClick={() => setAction({ remove: saved })}><networkIcons.remove aria-hidden />{panel.remove}</Button>
              </div>
            </article>
          )
        })}
        {panel.add && <Button type="button" variant="outline" className="justify-self-start" onClick={() => setAction({ edit: panel.initial })}><Plus aria-hidden />{panel.add}</Button>}
      </>}
    </section>
  )
}

function Editor({ action, panel, close }: { action: Action; panel: NonNullable<ReturnType<typeof destinationPanel>>; close: () => void }) {
  const session = useSession()
  const [draft, setDraft] = useState("edit" in action ? action.edit : null)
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
        else if (draft) await session.submitForm(session.saveDestination(destinationChange(draft)))
        close()
      })
    }}>
      {"remove" in action && <p className="text-sm wrap-anywhere">{panel.confirm} <strong>{action.remove.name}</strong></p>}
      {draft && <>
        {panel.fields.map(field => {
          const { id, label } = field
          const props = {
            id: "destination-" + id, value: draft[id],
            disabled: busy || (id === "apiKey" && draft.clear),
            onChange: (event: React.ChangeEvent<HTMLInputElement>) => setDraft({ ...draft, [id]: event.target.value }),
          }
          return (
            <div className="form-field" key={id}>
              <Label htmlFor={props.id}>{label}</Label>
              {id === "apiKey"
                ? <SecretInput {...props} revealable={false} placeholder={!draft.clear && draft.saved?.credential === "saved" ? panel.placeholder : ""} />
                : <TextInput {...props} required />}
              {"hint" in field && <small>{"editHint" in field && draft.saved ? field.editHint : field.hint}</small>}
            </div>
          )
        })}
        {draft.saved && draft.saved.credential !== "none" && <Label className="flex items-center gap-2 text-sm">
          <Checkbox checked={draft.clear} disabled={busy} onCheckedChange={value => setDraft({ ...draft, clear: value === true, apiKey: "" })} />
          {panel.clear}
        </Label>}
      </>}
      <footer className="sheet-foot mt-1 px-0 pb-3">
        {work.kind === "refused" && <p className="form-error" role="alert" data-shown="">{work.reason}</p>}
        <div className="sheet-actions">
          <Button type="button" variant="outline" disabled={busy} onClick={close}>{panel.cancel}</Button>
          <Button type="submit" disabled={busy}>{draft ? panel.save : panel.remove}</Button>
        </div>
      </footer>
    </form>
  )
}
