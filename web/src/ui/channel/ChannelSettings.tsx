import { X } from "lucide-react"
import { useEffect, useId, useMemo, useState, useSyncExternalStore, type KeyboardEvent, type SubmitEvent } from "react"

import { channelSettings, channelTitle, layout, topicEditor, topicText } from "@/core/presentation"
import type { BufferId, Moderation, ModerationKind } from "@/protocol"

import { Panel, TextInput, useLookups, useSession, useSessionState } from "../kit"
import { Button, Checkbox, Label, toast } from "../primitives"
import { entryCredit } from "./settings"

type Change = channelSettings.Change
type Changes = channelSettings.Changes
type Slot = channelSettings.Slot

type Props = { readonly buffer: BufferId | null; readonly onClose: () => void }

const nothing: readonly ModerationKind[] = []

export function ChannelSettings({ buffer, onClose }: Props) {
  const name = useSessionState((state) => state.buffers.find((entry) => entry.id === buffer && entry.kind === "channel")?.name ?? "")
  const title = channelTitle(name)
  return (
    <Panel open={buffer !== null && name !== ""} onClose={onClose} name="channel" title={title}>
      <header className="sheet-head">
        <p className="sheet-title" aria-hidden>
          {title}
        </p>
        <Button type="button" variant="ghost" size="icon" aria-label="Close" onClick={onClose}>
          <X aria-hidden />
        </Button>
      </header>
      {buffer !== null && name !== "" && <Body key={buffer} id={buffer} />}
    </Panel>
  )
}

type Act = (slot: Slot, action: Moderation) => void

function openEditor(id: BufferId, session: ReturnType<typeof useSession>, lookups: ReturnType<typeof useLookups>) {
  let request: AbortController | undefined
  const read = () => {
    request?.abort()
    request = new AbortController()
    return lookups.channelSettings(id, request.signal)
  }
  const panel = channelSettings.editor(read, (action) => session.submitForm(session.moderate(id, action)), toast)
  return {
    ...panel,
    close() {
      panel.close()
      request?.abort()
    },
  }
}

function Body({ id }: { readonly id: BufferId }) {
  const session = useSession()
  const lookups = useLookups()
  const topic = useSessionState((state) => state.buffers.find((entry) => entry.id === id)?.topic?.text ?? "")
  const sealed = useSessionState((state) => state.buffers.find((entry) => entry.id === id)?.topic?.sealed === true)
  const editor = useMemo(() => openEditor(id, session, lookups), [id, lookups, session])
  const { data, error, changes } = useSyncExternalStore(editor.subscribe, editor.get)
  const outside = useSessionState((state) => channelSettings.lastOutsideChange(state.timelines.get(id)))
  useEffect(() => editor.observe(outside), [editor, outside])
  useEffect(() => {
    const refresh = () => {
      if (!document.hidden) void editor.refresh()
    }
    const shown = () => {
      if (!document.hasFocus()) refresh()
    }
    editor.start(session.onResume)
    document.addEventListener("visibilitychange", shown)
    window.addEventListener("online", refresh)
    return () => {
      document.removeEventListener("visibilitychange", shown)
      window.removeEventListener("online", refresh)
      editor.close()
    }
  }, [editor, session])

  const act: Act = (slot, action) => void editor.act(slot, action)
  const may = data?.may ?? nothing
  const settings = data && channelSettings.shown(data.settings, changes)
  const modes = settings && channelSettings.modes(settings, may)
  return (
    <div className="sheet-body channel-settings">
      <TopicField current={topic} sealed={sealed} topicLock={settings?.topicLock ?? false} may={may} change={changes.get("topic")} act={act} />
      {!data && error === undefined && (
        <div className="skeleton" role="status" aria-label="Asking the server how the channel is set">
          <span />
          <span />
          <span />
        </div>
      )}
      {error !== undefined && (
        <div className="search-message" role="alert">
          <p>{error}</p>
          <Button type="button" variant="outline" onClick={() => void editor.refresh()}>
            Try again
          </Button>
        </div>
      )}
      {modes && <Modes modes={modes} changes={changes} act={act} />}
      {modes && modes.lists.length > 0 && <Lists lists={modes.lists} changes={changes} act={act} />}
    </div>
  )
}

function useSealedTopics(current: string, sealed: boolean) {
  const [seen, setSeen] = useState<readonly string[]>(() => channelSettings.sealedTopics([], { text: current, sealed }))
  const more = channelSettings.sealedTopics(seen, { text: current, sealed })
  if (more !== seen) {
    setSeen(more)
  }
  return more
}

function useDraft(current: string): readonly [string, (text: string) => void, string] {
  const [draft, setDraft] = useState({ text: current, base: current })
  const follow = channelSettings.followDraft(draft.base, draft.text, current)
  if (follow) {
    setDraft({ text: current, base: current })
  }
  return [follow ? current : draft.text, (text: string) => setDraft((was) => ({ ...was, text })), follow ? current : draft.base]
}

function Failure({ change }: { readonly change: Change | undefined }) {
  return (
    <p className="form-error" role="alert" data-shown={change?.state === "failed" ? "" : undefined}>
      {change?.state === "failed" ? change.reason : ""}
    </p>
  )
}

const stateOf = (change: Change | undefined) => ({
  "data-sending": change?.state === "sending" ? "" : undefined,
  "data-landed": change?.state === "landed" ? "" : undefined,
})

function TopicField({ current, sealed, topicLock, may, change, act }: { readonly current: string; readonly sealed: boolean; readonly topicLock: boolean; readonly may: readonly ModerationKind[]; readonly change: Change | undefined; readonly act: Act }) {
  const headingId = useId()
  const [draft, setDraft, base] = useDraft(current)
  const seen = useSealedTopics(current, sealed)
  const { locked, hint, placeholder, action, request } = topicEditor(current, draft, topicLock, may, seen.includes(base))
  const sending = change?.state === "sending"
  const save = (event?: SubmitEvent<HTMLFormElement>) => {
    event?.preventDefault()
    if (!sending && request !== null) {
      act("topic", request)
    }
  }
  const enter = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
      event.preventDefault()
      save()
    }
  }
  return (
    <form className="setting channel-topic" onSubmit={save} {...stateOf(change)}>
      <h3 id={headingId}>Topic</h3>
      <textarea
        aria-labelledby={headingId}
        className="channel-topic-text"
        value={draft}
        rows={2}
        style={{ minBlockSize: `${layout.topicMinLines}lh`, maxBlockSize: `${layout.topicMaxLines}lh` }}
        readOnly={locked || sending}
        placeholder={placeholder}
        onChange={(event) => setDraft(topicText(event.target.value))}
        onKeyDown={enter}
      />
      {locked ? (
        <p className="settings-hint">{hint}</p>
      ) : (
        <div className="channel-actions">
          <Button type="submit" size="sm" disabled={sending || request === null}>
            {sending ? "Saving…" : action}
          </Button>
        </div>
      )}
      <Failure change={change} />
    </form>
  )
}

function Modes({ modes, changes, act }: { readonly modes: channelSettings.Modes; readonly changes: Changes; readonly act: Act }) {
  const headingId = useId()
  return (
    <section className="setting" aria-labelledby={headingId}>
      <h3 id={headingId}>{modes.title}</h3>
      {modes.hint && <p className="settings-hint">{modes.hint}</p>}
      {modes.note !== undefined && <p className="settings-hint">{modes.note}</p>}
      <ul className="channel-switches">
        {modes.toggles.map((each) => (
          <SwitchRow key={each.kind} {...each} change={changes.get(each.kind)} act={act} />
        ))}
      </ul>
      {modes.fields.map((field) => <ModeField key={field.kind} field={field} change={changes.get(field.kind)} act={act} />)}
    </section>
  )
}

type SwitchProps = channelSettings.Modes["toggles"][number] & {
  readonly change: Change | undefined
  readonly act: Act
}

function SwitchRow({ kind, label, hint, on, request, change, act }: SwitchProps) {
  const hintId = useId()
  return (
    <li className="channel-row" {...stateOf(change)}>
      <Label className="form-check">
        <Checkbox
          checked={on}
          disabled={!request || change?.state === "sending"}
          aria-describedby={hintId}
          onCheckedChange={() => {
            if (request) act(kind, request)
          }}
        />
        <span>{label}</span>
      </Label>
      <Waiting id={hintId} hint={hint} />
      <Failure change={change} />
    </li>
  )
}

function Waiting({ id, hint }: { readonly id?: string; readonly hint: string }) {
  return (
    <p id={id} className="channel-hint">
      <span>{hint}</span>
      <span className="channel-wait" aria-hidden>
        {channelSettings.waiting}
      </span>
    </p>
  )
}

function ModeField({ field, change, act }: { readonly field: channelSettings.Field; readonly change: Change | undefined; readonly act: Act }) {
  const fieldId = useId()
  const { kind, current, allowed, label, hint, placeholder } = field
  const [draft, setDraft] = useDraft(current ?? "")
  const [wrong, setWrong] = useState(false)
  const sending = change?.state === "sending"
  const { set, remove, dirty, error } = channelSettings.fieldEdit(field, draft)
  const submit = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    setWrong(error !== null)
    if (!sending && set) act(kind, set)
  }
  return (
    <form className="channel-row channel-field" onSubmit={submit} {...stateOf(change)}>
      <Label htmlFor={fieldId}>{label}</Label>
      {allowed ? (
        <div className="channel-inline">
          <TextInput
            id={fieldId}
            inputMode={kind === "limit" ? "numeric" : undefined}
            value={draft}
            readOnly={sending}
            placeholder={placeholder}
            aria-invalid={wrong || undefined}
            onChange={(event) => {
              setWrong(false)
              setDraft(event.target.value)
            }}
          />
          <Button type="submit" size="sm" disabled={sending || !dirty}>Set</Button>
          {remove && (
            <Button type="button" size="sm" variant="outline" disabled={sending} onClick={() => act(kind, remove)}>Remove</Button>
          )}
        </div>
      ) : (
        <p id={fieldId} className="channel-value">{current ?? placeholder}</p>
      )}
      <Waiting hint={hint} />
      {wrong && error ? <p className="form-error" role="alert" data-shown="">{error}</p> : <Failure change={change} />}
    </form>
  )
}

function Lists({ lists, changes, act }: { readonly lists: channelSettings.Modes["lists"]; readonly changes: Changes; readonly act: Act }) {
  const headingId = useId()
  const [now] = useState(() => Date.now())
  return (
    <section className="setting" aria-labelledby={headingId}>
      <h3 id={headingId}>Lists</h3>
      {lists.map((list) => {
        return (
          <details key={list.name} className="channel-list" data-list={list.name}>
            <summary>
              <span>{list.title}</span>
              <span className="channel-count">{list.count}</span>
            </summary>
            <p className="settings-hint">{list.hint}</p>
            {list.empty && <p className="channel-empty">{list.empty}</p>}
            {list.entries.length > 0 && (
              <ul className="channel-entries">
                {list.entries.map((entry) => {
                  const { slot, remove } = entry
                  const change = changes.get(slot)
                  const sending = change?.state === "sending"
                  const credit = entryCredit(entry, now)
                  return (
                    <li key={entry.mask} className="channel-entry" {...stateOf(change)}>
                      <div className="channel-entry-text">
                        <code>{entry.mask}</code>
                        {credit !== "" && <small>{credit}</small>}
                      </div>
                      {remove && (
                        <Button
                          type="button"
                          size="sm"
                          variant="outline"
                          disabled={sending}
                          aria-label={entry.label}
                          onClick={() => act(slot, remove)}
                        >
                          {sending ? "Removing…" : "Remove"}
                        </Button>
                      )}
                      <Failure change={change} />
                    </li>
                  )
                })}
              </ul>
            )}
          </details>
        )
      })}
    </section>
  )
}
