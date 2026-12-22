import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react"

import { createStorageEditor, storagePanel, trackerWording } from "@/core/presentation"

import { TextInput, useLookups, useSession } from "../kit"
import { DeleteConversation } from "../networks"
import { Button, Checkbox, Label } from "../primitives"

export function StorageSettings() {
  const lookups = useLookups()
  const session = useSession()
  const editor = useMemo(() => createStorageEditor({
    read: lookups.storage,
    preview: lookups.previewRetention,
    confirm: session.confirmRetention,
    setType: session.setChannelType,
    saveLogging: session.saveLogging,
    previewCleanup: lookups.previewCleanup,
    confirmCleanup: session.confirmCleanup,
    cleanupStatus: lookups.cleanupStatus,
    formFailure: session.formFailure,
  }), [lookups, session])
  const state = useSyncExternalStore(editor.subscribe, editor.get)
  const [deleting, setDeleting] = useState<number | null>(null)
  const { dispatch } = editor
  const { busy, problem, unavailable, retry, saved, paused, usage, warning, scope, draft, picker, review, logging, cleanup, progress, canClean, clean, labels } = useMemo(() => storagePanel(state, trackerWording), [state])
  const back = useRef<HTMLButtonElement>(null)
  const search = useRef<HTMLInputElement>(null)
  const status = useRef<HTMLElement>(null)
  const choosing = picker !== null
  const editing = logging !== null
  const eventButton = useRef<HTMLButtonElement>(null)
  const wasEditing = useRef(false)
  const cleanButton = useRef<HTMLButtonElement>(null)
  const wasCleaning = useRef(false)
  const cleaning = cleanup !== null
  const reviewingCleanup = Boolean(cleanup?.review)
  useEffect(() => {
    dispatch({ kind: "enter" })
    return () => dispatch({ kind: "leave" })
  }, [dispatch])
  useEffect(() => {
    if (review || editing || cleaning) back.current?.focus()
    else if (wasEditing.current) eventButton.current?.focus({ preventScroll: true })
    else if (wasCleaning.current) {
      const button = cleanButton.current
      if (button && !button.disabled) button.focus()
      else status.current?.focus()
    }
    wasEditing.current = editing
    wasCleaning.current = cleaning
  }, [review, editing, cleaning, reviewingCleanup])

  useEffect(() => {
    if (choosing) search.current?.focus()
  }, [choosing])
  useEffect(() => {
    if (problem || saved) status.current?.scrollIntoView({ block: "nearest" })
  }, [problem, saved])

  return (
    <div className="storage-settings" aria-busy={!!busy}>
      {!logging && !cleanup && <section className="setting" ref={status} tabIndex={-1}>
        <h3>{labels.messageHistory}</h3>
        {usage && <p className="settings-hint">{usage}</p>}
        {warning && <p role="status" className="text-sm text-destructive">{warning}</p>}
        {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
        {unavailable && <p role="status" className="settings-hint">{unavailable}</p>}
        {(busy ?? saved) && <p role="status" className="text-sm">{busy ?? saved}</p>}
        {retry && <Button variant="outline" onClick={() => dispatch({ kind: "enter" })}>{labels.retry}</Button>}
        {progress && !review && !picker && (
          <>
            <p className="text-sm" role="status">{progress.title} · {progress.detail}</p>
            {progress.stop && <Button disabled={!!busy} variant="outline" onClick={() => dispatch({ kind: "stopCleanup" })}>{progress.stop}</Button>}
          </>
        )}
        {paused && !review && !picker && (
          <>
            <p className="settings-hint">{labels.paused}</p>
            <Button disabled={!!busy} variant="outline" onClick={() => dispatch({ kind: "resume" })}>{labels.resume}</Button>
          </>
        )}
      </section>}
      {picker ? (
        <section className="setting">
          <h3>{labels.change}</h3>
          <TextInput ref={search} role="searchbox" aria-label={labels.find} placeholder={labels.find} value={picker.search} onChange={event => dispatch({ kind: "search", text: event.target.value })} />
          {!picker.choices.length && <p className="settings-hint">{labels.none}</p>}
          <div className="grid min-w-0 gap-1">
            {picker.choices.map(item => (
              <Button key={item.key} variant="outline" className="h-auto min-w-0 flex-col items-start gap-0.5 py-2 text-left whitespace-normal" onClick={() => dispatch({ kind: "select", text: item.key })}>
                <span className="max-w-full truncate">{item.label}</span>
                <span className="text-xs font-normal text-muted-foreground">{item.summary}</span>
              </Button>
            ))}
          </div>
          <div className="flex flex-wrap gap-2">
            {picker.previous && <Button variant="outline" onClick={() => dispatch({ kind: "previous" })}>{labels.previous}</Button>}
            {picker.next && <Button variant="outline" onClick={() => dispatch({ kind: "next" })}>{labels.next}</Button>}
            <Button variant="ghost" onClick={() => dispatch({ kind: "back" })}>{labels.cancel}</Button>
          </div>
        </section>
      ) : cleanup ? (
        <section className="setting">
          <h3>{cleanup.review?.heading ?? cleanup.title}</h3>
          <p className="text-sm font-medium wrap-anywhere">{cleanup.target}</p>
          {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
          {busy && <p role="status" className="text-sm">{busy}</p>}
          {cleanup.review ? (
            <>
              <p className="settings-hint">{cleanup.review.range}</p>
              <ul className="text-sm">{cleanup.review.rows.map(row => <li key={row}>{row}</li>)}</ul>
              <p className="settings-hint">{cleanup.protected}</p>
              {cleanup.review.warning && <p className="text-sm">{cleanup.review.warning}</p>}
              <div className="flex flex-wrap gap-2">
                <Button ref={back} disabled={!!busy} variant="outline" onClick={() => dispatch({ kind: "back" })}>{labels.cancel}</Button>
                {cleanup.review.confirm && <Button variant="destructive" disabled={!!busy} onClick={() => dispatch({ kind: "removeEvents" })}>{cleanup.review.confirm}</Button>}
              </div>
            </>
          ) : (
            <>
              <p className="settings-hint">{cleanup.help}</p>
              <p className="settings-hint">{cleanup.protected}</p>
              <div className="grid grid-cols-2 gap-3">
                {cleanup.choices.map(row => <Label key={row.key} className="flex gap-2">
                  <Checkbox checked={row.selected} disabled={!!busy} onCheckedChange={() => dispatch({ kind: "cleanupEvent", text: row.key })} />
                  {row.title}
                </Label>)}
              </div>
              <Label className="flex gap-2">
                <Checkbox checked={cleanup.includeEarlier} disabled={!!busy} onCheckedChange={() => dispatch({ kind: "cleanupEarlier" })} />
                {cleanup.earlier}
              </Label>
              <div className="flex flex-wrap gap-2">
                <Button ref={back} disabled={!!busy} variant="outline" onClick={() => dispatch({ kind: "back" })}>{labels.cancel}</Button>
                <Button disabled={!!busy || !cleanup.canReview} onClick={() => dispatch({ kind: "reviewCleanup" })}>{cleanup.submit}</Button>
              </div>
            </>
          )}
        </section>
      ) : logging ? (
        <section className="setting min-w-0" ref={status}>
          <h3>{labels.logging}</h3>
          {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
          {busy && <p role="status" className="text-sm">{busy}</p>}
          <p className="font-medium break-words">{logging.target}</p>
          <p className="settings-hint">{logging.help}</p>
          <p className="settings-hint">{logging.note}</p>
          <div className="flex flex-wrap gap-2">
            <Button ref={back} variant="outline" disabled={!!busy} onClick={() => dispatch({ kind: "back" })}>{labels.cancel}</Button>
            <Button variant="outline" disabled={!!busy || !logging.canReset} onClick={() => dispatch({ kind: "resetEvents" })}>{logging.reset}</Button>
          </div>
          <div className="@container grid min-w-0 gap-4">
            {logging.rows.map(row => (
              <div key={row.key} className="grid min-w-0 gap-1 @min-[27rem]:grid-cols-[1fr_auto] @min-[27rem]:items-center" role="group" aria-label={row.title}>
                <div>
                  <h4 className="text-sm font-medium">{row.title}</h4>
                  {row.detail && <p className="settings-hint">{row.detail}</p>}
                </div>
                <div className="grid min-w-0 auto-cols-fr grid-flow-col gap-1 @min-[27rem]:w-52">
                  {row.options.map(option => (
                    <Button key={option.key} className="min-w-0 px-2" aria-pressed={option.selected} disabled={!!busy}
                      variant={option.selected ? "default" : "outline"} onClick={() => dispatch({ kind: "event", text: option.key })}>
                      {option.label}
                    </Button>
                  ))}
                </div>
              </div>
            ))}
          </div>
          <p className="settings-hint" role="status">{logging.summary}</p>
          <Button disabled={!!busy || !logging.dirty} onClick={() => dispatch({ kind: "saveEvents" })}>{logging.submit}</Button>
        </section>
      ) : review ? (
        <section className="setting">
          <h3>{review.title}</h3>
          <p className="text-sm font-medium wrap-anywhere">{review.policy}</p>
          <p className="text-sm" role="status">{review.summary}</p>
          {review.detail && <p className="settings-hint">{review.detail}</p>}
          {review.examples.length > 0 && <ul className="text-sm">{review.examples.map(line => <li key={line} className="wrap-anywhere">{line}</li>)}</ul>}
          {review.remaining && <p className="settings-hint">{review.remaining}</p>}
          <p className="text-sm">{review.warning}</p>
          <div className="flex flex-wrap gap-2">
            <Button ref={back} disabled={!!busy} variant="outline" onClick={() => dispatch({ kind: "back" })}>{labels.cancel}</Button>
            <Button variant={review.expires ? "destructive" : "default"} disabled={!!busy} onClick={() => dispatch({ kind: "confirm" })}>{review.confirm}</Button>
          </div>
        </section>
      ) : scope && (
        <>
          <section className="setting">
            <h3 className="wrap-anywhere">{scope.label}</h3>
            <p className="settings-hint">{scope.current}</p>
            <Button disabled={!!busy} className="h-auto min-h-9 whitespace-normal" variant="outline" onClick={() => dispatch({ kind: "choose" })}>{labels.change}</Button>
          </section>
          {scope.channel && (
            <section className="setting">
              <h3>{labels.type}</h3>
              <p className="settings-hint">{scope.channel.auto} {labels.typeHelp}</p>
              <div role="group" aria-label={labels.type} className="flex flex-wrap gap-2">
                {(["auto", "chat", "announce"] as const).map(type => (
                  <Button key={type} variant={scope.channel?.type === type ? "default" : "outline"} aria-pressed={scope.channel?.type === type} disabled={!!busy} onClick={() => dispatch({ kind: "type", text: type })}>
                    {labels[type]}
                  </Button>
                ))}
              </div>
            </section>
          )}
          <section className="setting">
            <h3>{labels.retention}</h3>
            <div className="flex flex-wrap gap-2" role="group" aria-label={labels.retention}>
              {(["inherit", "forever", "limited"] as const).map(mode => mode === "inherit" && !scope.inherited ? null : (
                <Button key={mode} className="h-auto min-h-9 whitespace-normal" variant={draft.mode === mode ? "default" : "outline"} aria-pressed={draft.mode === mode} disabled={!!busy} onClick={() => dispatch({ kind: "mode", text: mode })}>
                  {mode === "forever" ? labels.keep : mode === "limited" ? labels.limits : scope.inherited}
                </Button>
              ))}
            </div>
            {scope.next && <p className="settings-hint">{scope.next}</p>}
            {draft.mode === "limited" && (
              <>
                <p className="settings-hint">{labels.help}</p>
                <div className="grid grid-cols-2 gap-3">
                  {(["days", "count"] as const).map(kind => (
                    <Label key={kind} className="grid min-w-0 gap-2">
                      {labels[kind]}
                      <TextInput inputMode="numeric" disabled={!!busy} value={draft[kind]} onChange={event => dispatch({ kind, text: event.target.value })} />
                    </Label>
                  ))}
                </div>
                <Label className="flex gap-2">
                  <Checkbox checked={draft.earlier} disabled={!!busy} onCheckedChange={() => dispatch({ kind: "earlier" })} />
                  {labels.earlier}
                </Label>
              </>
            )}
            <p className="settings-hint">{labels.protected}</p>
            <Button disabled={!!busy} onClick={() => dispatch({ kind: "review" })}>{labels.review}</Button>
          </section>
          {scope.events && (
            <section className="setting">
              <h3>{labels.logging}</h3>
              <p className="settings-hint">{scope.events}</p>
              <div className="flex flex-wrap gap-2">
                <Button ref={eventButton} variant="outline" disabled={!!busy} onClick={() => dispatch({ kind: "logging" })}>{labels.editEvents}</Button>
                {canClean && <Button ref={cleanButton} variant="outline" disabled={!!busy} onClick={() => dispatch({ kind: "cleanup" })}>{clean}</Button>}
              </div>
            </section>
          )}
          {scope.deletion && (
            <section className="setting">
              <h3>{scope.deletion.title}</h3>
              <p className="settings-hint">{scope.deletion.help}</p>
              <div className="flex flex-wrap gap-2">
                <Button variant="outline" className="h-auto min-h-9 whitespace-normal text-destructive" disabled={!!busy} data-storage-delete onClick={() => setDeleting(scope.deletion?.room ?? null)}>{scope.deletion.action}</Button>
              </div>
            </section>
          )}
        </>
      )}
      <DeleteConversation room={deleting} onClose={() => setDeleting(null)} onDeleted={() => dispatch({ kind: "deleted" })} />
    </div>
  )
}
