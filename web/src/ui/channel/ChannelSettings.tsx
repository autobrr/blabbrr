import { useQuery, useQueryClient } from "@tanstack/react-query"
import { X } from "lucide-react"
import { useEffect, useId, useRef, useState, type KeyboardEvent, type SubmitEvent } from "react"

import type { BufferId, ChannelList, ChannelSettings as Reading, Moderation, ModerationKind } from "@/protocol"

import { Panel, TextInput, useLookups, useSession, useSessionState, useThrottled } from "../kit"
import { Button, Checkbox, Label, toast } from "../primitives"
import { applied, changed, entryCredit, entrySlot, lastOutsideChange, limitText, listWords, shown, switches, type Change, type Changes, type Settings, type Slot, type Switch } from "./settings"

type Props = { readonly buffer: BufferId | null; readonly onClose: () => void }

const outsideSettleMs = 1_000
const landedMs = 900
const failedWords = "That did not work. Try again."
const nothing: readonly ModerationKind[] = []

export function ChannelSettings({ buffer, onClose }: Props) {
  const name = useSessionState((state) => state.buffers.find((entry) => entry.id === buffer && entry.kind === "channel")?.name ?? "")
  const title = `${name} settings`
  return (
    <Panel open={buffer !== null && name !== ""} onClose={onClose} name="channel" title={title} phone="drawer">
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

function Body({ id }: { readonly id: BufferId }) {
  const session = useSession()
  const lookups = useLookups()
  const client = useQueryClient()
  const topic = useSessionState((state) => state.buffers.find((entry) => entry.id === id)?.topic?.text ?? "")
  const read = useQuery({
    queryKey: ["channel-settings", id],
    queryFn: ({ signal }) => lookups.channelSettings(id, signal),
    staleTime: 0,
    gcTime: 0,
    retry: false,
  })
  const [changes, setChanges] = useState<Changes>(new Map())
  const outside = useThrottled(
    useSessionState((state) => lastOutsideChange(state.timelines.get(id))),
    outsideSettleMs,
  )
  const seen = useRef(outside)
  useEffect(() => {
    if (outside !== seen.current) {
      seen.current = outside
      void client.invalidateQueries({ queryKey: ["channel-settings", id] })
    }
  }, [outside, client, id])

  const act: Act = (slot, action) => {
    const settle = (change: Change | null) => setChanges((current) => changed(current, slot, change))
    settle({ state: "sending", action })
    void (async () => {
      try {
        const result = await session.moderate(id, action)
        const queryKey = ["channel-settings", id]
        const reading = client.isFetching({ queryKey }) > 0
        if (reading) {
          await client.cancelQueries({ queryKey })
        }
        if (result.confirmed) {
          client.setQueryData<Reading>(queryKey, (data) => (data === undefined ? data : { ...data, settings: applied(data.settings, action) }))
          const landed: Change = { state: "landed", action }
          settle(landed)
          setTimeout(() => setChanges((current) => (current.get(slot) === landed ? changed(current, slot, null) : current)), landedMs)
        } else {
          settle(null)
        }
        if (reading || !result.confirmed) {
          void client.invalidateQueries({ queryKey })
        }
        if (result.note !== undefined) {
          toast(result.note)
        }
      } catch (error) {
        settle({ state: "failed", reason: error instanceof Error ? error.message : failedWords })
      }
    })()
  }

  const may = read.data?.may ?? nothing
  const settings = read.data === undefined ? null : shown(read.data.settings, changes)
  const topicLocked = settings !== null && settings.topicLock && !may.includes("topicLock")
  return (
    <div className="sheet-body channel-settings">
      <TopicField current={topic} locked={topicLocked} change={changes.get("topic")} act={act} />
      {read.isPending && (
        <div className="skeleton" role="status" aria-label="Asking the server how the channel is set">
          <span />
          <span />
          <span />
        </div>
      )}
      {read.isError && (
        <div className="search-message" role="alert">
          <p>{read.error.message}</p>
          <Button type="button" variant="outline" onClick={() => void read.refetch()}>
            Try again
          </Button>
        </div>
      )}
      {settings !== null && <Modes settings={settings} may={may} changes={changes} act={act} />}
      {settings !== null && settings.lists.length > 0 && <Lists lists={settings.lists} may={may} changes={changes} act={act} />}
    </div>
  )
}

function useDraft(current: string): readonly [string, (text: string) => void] {
  const [draft, setDraft] = useState({ text: current, base: current })
  if (draft.base !== current && (draft.text === draft.base || draft.text === current)) {
    setDraft({ text: current, base: current })
  }
  return [draft.text, (text: string) => setDraft((was) => ({ ...was, text }))]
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

function TopicField({ current, locked, change, act }: { readonly current: string; readonly locked: boolean; readonly change: Change | undefined; readonly act: Act }) {
  const headingId = useId()
  const [draft, setDraft] = useDraft(current)
  const sending = change?.state === "sending"
  const save = (event?: SubmitEvent<HTMLFormElement>) => {
    event?.preventDefault()
    if (!locked && !sending && draft.trim() !== current.trim()) {
      act("topic", { kind: "topic", text: draft.trim() })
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
        readOnly={locked || sending}
        placeholder={locked ? "No topic." : "What the channel is about."}
        onChange={(event) => setDraft(event.target.value.replace(/[\r\n]+/g, " "))}
        onKeyDown={enter}
      />
      {locked ? (
        <p className="settings-hint">The topic is locked. Only channel operators can change it.</p>
      ) : (
        <div className="channel-actions">
          <Button type="submit" size="sm" disabled={sending || draft.trim() === current.trim()}>
            {sending ? "Saving…" : draft.trim() === "" && current !== "" ? "Clear the topic" : "Save the topic"}
          </Button>
        </div>
      )}
      <Failure change={change} />
    </form>
  )
}

function Modes({ settings, may, changes, act }: { readonly settings: Settings; readonly may: readonly ModerationKind[]; readonly changes: Changes; readonly act: Act }) {
  const headingId = useId()
  const anyAllowed = switches.some((each) => may.includes(each.kind)) || may.includes("key") || may.includes("limit")
  return (
    <section className="setting" aria-labelledby={headingId}>
      <h3 id={headingId}>Who can join and talk</h3>
      {!anyAllowed && <p className="settings-hint">Only channel operators can change these.</p>}
      {settings.note !== undefined && <p className="settings-hint">{settings.note}</p>}
      <ul className="channel-switches">
        {switches.map((each) => (
          <SwitchRow key={each.kind} kind={each.kind} label={each.label} hint={each.hint} on={settings[each.kind]} allowed={may.includes(each.kind)} change={changes.get(each.kind)} act={act} />
        ))}
      </ul>
      <KeyField current={settings.key} allowed={may.includes("key")} change={changes.get("key")} act={act} />
      <LimitField current={settings.limit} allowed={may.includes("limit")} change={changes.get("limit")} act={act} />
    </section>
  )
}

type SwitchProps = {
  readonly kind: Switch
  readonly label: string
  readonly hint: string
  readonly on: boolean
  readonly allowed: boolean
  readonly change: Change | undefined
  readonly act: Act
}

function SwitchRow({ kind, label, hint, on, allowed, change, act }: SwitchProps) {
  const hintId = useId()
  return (
    <li className="channel-row" {...stateOf(change)}>
      <Label className="form-check">
        <Checkbox
          checked={on}
          disabled={!allowed}
          aria-describedby={hintId}
          onCheckedChange={(checked) => {
            if (change?.state !== "sending") {
              act(kind, { kind, on: checked === true })
            }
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
        Waiting for the server…
      </span>
    </p>
  )
}

function KeyField({ current, allowed, change, act }: { readonly current: string | undefined; readonly allowed: boolean; readonly change: Change | undefined; readonly act: Act }) {
  const fieldId = useId()
  const [draft, setDraft] = useDraft(current ?? "")
  const sending = change?.state === "sending"
  const set = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    act("key", { kind: "key", on: true, text: draft })
  }
  return (
    <form className="channel-row channel-field" onSubmit={set} {...stateOf(change)}>
      <Label htmlFor={fieldId}>Key</Label>
      {allowed ? (
        <div className="channel-inline">
          <TextInput id={fieldId} value={draft} readOnly={sending} placeholder="No key" onChange={(event) => setDraft(event.target.value)} />
          <Button type="submit" size="sm" disabled={sending || draft.trim() === "" || draft.trim() === current}>
            Set
          </Button>
          {current !== undefined && (
            <Button type="button" size="sm" variant="outline" disabled={sending} onClick={() => act("key", { kind: "key", text: current })}>
              Remove
            </Button>
          )}
        </div>
      ) : (
        <p id={fieldId} className="channel-value">
          {current ?? "No key"}
        </p>
      )}
      <Waiting hint="People need it to join." />
      <Failure change={change} />
    </form>
  )
}

function LimitField({ current, allowed, change, act }: { readonly current: number | undefined; readonly allowed: boolean; readonly change: Change | undefined; readonly act: Act }) {
  const fieldId = useId()
  const shownLimit = current === undefined ? "" : String(current)
  const [draft, setDraft] = useDraft(shownLimit)
  const [wrong, setWrong] = useState(false)
  const sending = change?.state === "sending"
  const set = (event: SubmitEvent<HTMLFormElement>) => {
    event.preventDefault()
    const limit = limitText(draft)
    setWrong(limit === null)
    if (limit !== null) {
      act("limit", { kind: "limit", on: true, text: limit })
    }
  }
  return (
    <form className="channel-row channel-field" onSubmit={set} {...stateOf(change)}>
      <Label htmlFor={fieldId}>User limit</Label>
      {allowed ? (
        <div className="channel-inline">
          <TextInput
            id={fieldId}
            inputMode="numeric"
            value={draft}
            readOnly={sending}
            placeholder="No limit"
            aria-invalid={wrong || undefined}
            onChange={(event) => {
              setWrong(false)
              setDraft(event.target.value)
            }}
          />
          <Button type="submit" size="sm" disabled={sending || draft.trim() === "" || draft.trim() === shownLimit}>
            Set
          </Button>
          {current !== undefined && (
            <Button type="button" size="sm" variant="outline" disabled={sending} onClick={() => act("limit", { kind: "limit" })}>
              Remove
            </Button>
          )}
        </div>
      ) : (
        <p id={fieldId} className="channel-value">
          {current ?? "No limit"}
        </p>
      )}
      <Waiting hint="Nobody else can join once this many people are in." />
      {wrong ? (
        <p className="form-error" role="alert" data-shown="">
          A user limit has to be a whole number above zero.
        </p>
      ) : (
        <Failure change={change} />
      )}
    </form>
  )
}

function Lists({ lists, may, changes, act }: { readonly lists: readonly ChannelList[]; readonly may: readonly ModerationKind[]; readonly changes: Changes; readonly act: Act }) {
  const headingId = useId()
  const [now] = useState(() => Date.now())
  return (
    <section className="setting" aria-labelledby={headingId}>
      <h3 id={headingId}>Lists</h3>
      {lists.map((list) => {
        const words = listWords[list.name]
        const lifts = may.includes(words.lift)
        return (
          <details key={list.name} className="channel-list" data-list={list.name}>
            <summary>
              <span>{words.title}</span>
              <span className="channel-count">{list.note === undefined ? list.entries.length : "?"}</span>
            </summary>
            <p className="settings-hint">{list.note ?? words.hint}</p>
            {list.note === undefined && list.entries.length === 0 && <p className="channel-empty">{words.empty}</p>}
            {list.entries.length > 0 && (
              <ul className="channel-entries">
                {list.entries.map((entry) => {
                  const slot = entrySlot(list.name, entry.mask)
                  const change = changes.get(slot)
                  const sending = change?.state === "sending"
                  const credit = entryCredit(entry, now)
                  return (
                    <li key={entry.mask} className="channel-entry" {...stateOf(change)}>
                      <div className="channel-entry-text">
                        <code>{entry.mask}</code>
                        {credit !== "" && <small>{credit}</small>}
                      </div>
                      {lifts && (
                        <Button
                          type="button"
                          size="sm"
                          variant="outline"
                          disabled={sending}
                          aria-label={`Remove ${entry.mask} from ${words.title.toLowerCase()}`}
                          onClick={() => act(slot, { kind: words.lift, mask: entry.mask })}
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
