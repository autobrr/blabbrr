import { useEffect, useMemo, useRef, useSyncExternalStore } from "react"

import { createStorageEditor, storagePanel } from "@/core/presentation"

import { TextInput, useLookups, useSession } from "../kit"
import { Button, Checkbox, Label } from "../primitives"

export function StorageSettings() {
  const lookups = useLookups()
  const session = useSession()
  const editor = useMemo(() => createStorageEditor({
    read: lookups.storage,
    preview: lookups.previewRetention,
    confirm: session.confirmRetention,
    setType: session.setChannelType,
    formFailure: session.formFailure,
  }), [lookups, session])
  const state = useSyncExternalStore(editor.subscribe, editor.get)
  const { dispatch } = editor
  const { busy, problem, saved, paused, usage, warning, scope, draft, picker, review, labels } = useMemo(() => storagePanel(state), [state])
  const back = useRef<HTMLButtonElement>(null)
  const search = useRef<HTMLInputElement>(null)
  const status = useRef<HTMLElement>(null)
  const choosing = picker !== null
  useEffect(() => {
    dispatch({ kind: "enter" })
    return () => dispatch({ kind: "leave" })
  }, [dispatch])
  useEffect(() => {
    if (review) back.current?.focus()
  }, [review])

  useEffect(() => {
    if (choosing) search.current?.focus()
  }, [choosing])
  useEffect(() => {
    if (problem || saved) status.current?.scrollIntoView({ block: "nearest" })
  }, [problem, saved])

  return (
    <div className="storage-settings" aria-busy={!!busy}>
      <section className="setting" ref={status}>
        <h3>{labels.messageHistory}</h3>
        {usage && <p className="settings-hint">{usage}</p>}
        {warning && <p role="status" className="text-sm text-destructive">{warning}</p>}
        {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
        {(busy ?? saved) && <p role="status" className="text-sm">{busy ?? saved}</p>}
        {!scope && !busy && <Button variant="outline" onClick={() => dispatch({ kind: "enter" })}>{labels.retry}</Button>}
        {paused && !review && !picker && (
          <>
            <p className="settings-hint">{labels.paused}</p>
            <Button disabled={!!busy} variant="outline" onClick={() => dispatch({ kind: "resume" })}>{labels.resume}</Button>
          </>
        )}
      </section>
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
        </>
      )}
    </div>
  )
}
