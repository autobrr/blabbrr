import { AtSign, X } from "lucide-react"
import { useEffect, useId, useRef, useSyncExternalStore, type CSSProperties } from "react"

import { isWordList, pingPanel, type PingEditor } from "@/core/presentation"
import type { BufferId, MessageId } from "@/protocol"

import { nickHue, TextInput, useSessionState } from "../kit"
import { Button } from "../primitives"

type Props = { readonly editor: PingEditor; readonly onJump: (buffer: BufferId, message: MessageId) => void }

export function PingWords({ editor, onJump }: Props) {
  const { dispatch } = editor
  const state = useSyncExternalStore(editor.subscribe, editor.get)
  const networks = useSessionState((session) => session.networks)
  const buffers = useSessionState((session) => session.buffers)
  const panel = pingPanel(state, networks, buffers)
  const { labels } = panel
  const field = useRef<HTMLInputElement>(null)
  const hintId = useId()
  useEffect(() => {
    dispatch({ kind: "enter" })
    return () => dispatch({ kind: "leave" })
  }, [dispatch])

  return (
    <div className="pings">
      <p id={hintId} className="pings-hint">{labels.hint}</p>
      <ul className="word-chips" aria-label={labels.list}>
        {panel.nicks.map((nick) => (
          <li key={`nick-${nick}`} className="word-chip" data-nick="" title={labels.always}>
            <AtSign size={13} aria-hidden />
            <span>{nick}</span>
            <span className="sr-only">, your nick, always on in channels</span>
          </li>
        ))}
        {panel.words.map(({ word, remove }) => (
          <li key={word} className="word-chip">
            <span>{word}</span>
            <button type="button" disabled={!panel.ready} aria-label={remove} title="Remove" onClick={() => {
              dispatch({ kind: "remove", text: word })
              field.current?.focus({ preventScroll: true })
            }}>
              <X size={14} aria-hidden />
            </button>
          </li>
        ))}
      </ul>
      <form className="pings-add" onSubmit={(event) => {
        event.preventDefault()
        dispatch({ kind: "submit" })
      }}>
        <TextInput
          ref={field}
          value={panel.draft}
          disabled={!panel.ready}
          placeholder={labels.placeholder}
          aria-label={labels.input}
          aria-describedby={hintId}
          enterKeyHint="done"
          onChange={(event) => dispatch({ kind: "type", text: event.target.value })}
          onPaste={(event) => {
            const text = event.clipboardData.getData("text")
            if (isWordList(text)) {
              event.preventDefault()
              dispatch({ kind: "paste", text })
            }
          }}
        />
        <Button type="submit" variant="outline" disabled={!panel.canAdd}>{labels.add}</Button>
      </form>
      <p className="pings-undo" role="status">
        {panel.undo !== null && (
          <>
            {panel.undo}
            <Button type="button" variant="link" size="sm" onClick={() => {
              dispatch({ kind: "undo" })
              field.current?.focus({ preventScroll: true })
            }}>{labels.undo}</Button>
          </>
        )}
      </p>
      <p className="form-error" role="alert" data-shown={panel.problem === null ? undefined : ""}>{panel.problem}</p>
      {panel.summary !== null && (
        <div className="ping-preview" aria-busy={panel.loading}>
          <p aria-live="polite">{panel.summary}</p>
          {panel.hits.length > 0 && (
            <ul>
              {panel.hits.map((hit) => (
                <li key={hit.id}>
                  <button type="button" className="ping-hit" title={labels.jump} onClick={() => onJump(hit.buffer, hit.id)}>
                    <span className="ping-where">
                      <span>{hit.where}</span>
                      <span className="ping-nick" style={{ "--hue": nickHue(hit.nick) } as CSSProperties}>{hit.nick}</span>
                    </span>
                    <span className="hit-text">{hit.before}<mark>{hit.match}</mark>{hit.after}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  )
}
