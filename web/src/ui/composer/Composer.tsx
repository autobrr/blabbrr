import { useQuery } from "@tanstack/react-query"
import { CornerDownRight, SendHorizontal, X } from "lucide-react"
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from "react"

import { completeNick, completionNames, insertMention, composerPanel, draftReply, replyBar, mentionAt, rankMentions, recentSpeakers, replyTarget, type Completion } from "@/core/presentation"
import type { Timeline } from "@/core/timeline"
import { type Buffer, type Member, type NetworkStatus } from "@/protocol"

import { useLookups, useSession } from "../kit"
import type { Members } from "../members"
import { Button, ToggleGroup, ToggleGroupItem } from "../primitives"
import { useDraft } from "./drafts"
import { MentionList } from "./MentionList"

type Props = { readonly buffer: Buffer; readonly members: Members; readonly network: NetworkStatus | null; readonly timeline: Timeline | null }

export function Composer({ buffer, members, network, timeline }: Props) {
  const session = useSession()
  const lookups = useLookups()
  const [draft, change] = useDraft(buffer.id)
  const input = useRef<HTMLTextAreaElement>(null)
  const completion = useRef<Completion | null>(null)
  const caretTo = useRef<number | null>(null)
  const [running, setRunning] = useState(false)
  const [refusal, setRefusal] = useState<string | null>(null)
  const [caret, setCaret] = useState(0)
  const [focused, setFocused] = useState(false)
  const [pointed, setPointed] = useState({ key: "", index: 0 })
  const [dismissed, setDismissed] = useState<number | null>(null)
  const mentionListId = useId()
  const replyTo = draft.replyTo

  const plan = useQuery({
    queryKey: ["reply-plan", replyTo?.to, draft.quote],
    queryFn: ({ signal }) => lookups.replyPlan(replyTo?.to ?? 0, draft.quote, signal),
    enabled: replyTo !== null,
    staleTime: 15_000,
    retry: false,
  })

  useLayoutEffect(() => {
    const at = caretTo.current
    if (at !== null && input.current !== null) {
      caretTo.current = null
      input.current.setSelectionRange(at, at)
    }
  })

  const speakers = useMemo(() => recentSpeakers(timeline), [timeline])
  const speakerNicks = useMemo(() => speakers.map((message) => message.nick), [speakers])
  const people = useMemo<readonly Member[]>(() => {
    if (buffer.kind === "query") {
      return [{ nick: buffer.name }]
    }
    return members.list ?? [...new Set(speakerNicks)].map((nick) => ({ nick }))
  }, [buffer.kind, buffer.name, members.list, speakerNicks])
  const mention = buffer.kind === "server" || !focused ? null : mentionAt(draft.text, caret)
  const stem = mention?.stem
  const self = network?.nick ?? ""
  const mentions = useMemo(() => (stem === undefined ? null : rankMentions(stem, people, speakerNicks, self)), [stem, people, speakerNicks, self])
  const mentionKey = mention === null ? "" : `${mention.start}:${mention.stem}`
  const listing = mention !== null && mentions !== null && dismissed !== mention.start ? mentions : null
  const activeMention = listing === null || listing.hits.length === 0 ? -1 : pointed.key === mentionKey ? Math.min(pointed.index, listing.hits.length - 1) : 0

  useEffect(() => {
    if (replyTo !== null) {
      input.current?.focus()
    }
  }, [replyTo])

  useEffect(() => {
    if (window.matchMedia("(hover: hover) and (pointer: fine)").matches) {
      input.current?.focus()
    }
  }, [buffer.id])

  const panel = composerPanel(buffer, network, draft.text, running)

  const runCommand = async (text: string, act: () => Promise<void> = () => session.command(buffer.id, text)) => {
    setRunning(true)
    setRefusal(null)
    try {
      await act()
      return true
    } catch (error) {
      setRefusal(error instanceof Error ? error.message : "That did not work.")
      return false
    } finally {
      setRunning(false)
    }
  }

  const refused = refusal !== null && (
    <p id={`composer-refusal-${buffer.id}`} className="composer-refusal" role="alert">
      {refusal}
    </p>
  )

  if (panel.kind !== "write") {
    return (
      <div className="composer-off">
        <p className="composer-note">{panel.note}</p>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={panel.disabled}
          onClick={() => void (panel.kind === "connect" ? runCommand("", () => session.setConnected(buffer.network, true)) : runCommand(panel.command))}
        >
          {panel.action}
        </Button>
        {refused}
      </div>
    )
  }

  const { server } = panel
  const submit = async () => {
    const text = draft.text
    if (panel.disabled) {
      return
    }
    completion.current = null
    if (panel.command) {
      if (await runCommand(text)) {
        change({ text: "", replyTo: null, quote: "auto" })
      }
      return
    }
    session.send(buffer.id, { text, quote: draft.quote, replyTo: replyTo ?? undefined })
    change({ text: "", replyTo: null, quote: "auto" })
  }

  const placeCaret = (text: string, at: number) => {
    if (input.current?.value === text) {
      input.current.setSelectionRange(at, at)
    } else {
      caretTo.current = at
    }
  }

  const pickMention = (nick: string) => {
    if (mention === null) {
      return
    }
    const next = insertMention(draft.text, mention, nick)
    completion.current = null
    input.current?.focus()
    placeCaret(next.text, next.caret)
    change({ text: next.text })
    setCaret(next.caret)
  }

  const steerMentions = (event: KeyboardEvent<HTMLTextAreaElement>): boolean => {
    if (listing === null || mention === null) {
      return false
    }
    const count = listing.hits.length
    const plain = !event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey
    if (event.key === "Escape") {
      setDismissed(mention.start)
      return true
    }
    if (count === 0 || !plain) {
      return false
    }
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      setPointed({ key: mentionKey, index: (activeMention + (event.key === "ArrowDown" ? 1 : count - 1)) % count })
      return true
    }
    const hit = listing.hits[activeMention]
    if ((event.key === "Enter" || event.key === "Tab") && hit !== undefined) {
      pickMention(hit.nick)
      return true
    }
    return false
  }

  const stepReply = (direction: -1 | 1) => {
    const next = replyTarget(speakers, replyTo?.to ?? null, direction)
    if (next !== undefined) change({ replyTo: next === null ? null : draftReply(next) })
  }

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.nativeEvent.isComposing) {
      return
    }
    if (steerMentions(event)) {
      event.preventDefault()
      return
    }
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault()
      void submit()
    } else if (event.key === "Tab" && !event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey) {
      const field = event.currentTarget
      const names = completionNames(speakers, members.list)
      const next = completeNick(field.value, field.selectionStart, names, completion.current)
      if (next !== null) {
        event.preventDefault()
        completion.current = next
        placeCaret(next.text, next.caret)
        change({ text: next.text })
      }
    } else if (event.key === "Escape" && replyTo !== null) {
      event.preventDefault()
      change({ replyTo: null })
    } else if (event.altKey && event.key === "ArrowUp") {
      event.preventDefault()
      stepReply(-1)
    } else if (event.altKey && event.key === "ArrowDown") {
      event.preventDefault()
      stepReply(1)
    }
  }

  return (
    <form
      className="composer"
      onSubmit={(event) => {
        event.preventDefault()
        void submit()
      }}
    >
      {replyTo !== null && (
        <div className="reply-bar">
          <CornerDownRight size={15} aria-hidden />
          <div className="reply-bar-main">
            <p className="reply-bar-target">
              {replyBar.target} <strong>{replyTo.nick}</strong>
              <span>{replyTo.snippet}</span>
            </p>
            <p className="reply-bar-plan" aria-live="polite">
              {plan.data === undefined ? (
                " "
              ) : (
                <>
                  {replyBar.before} <code>{plan.data.prefix}</code> {replyBar.after}
                </>
              )}
            </p>
          </div>
          <ToggleGroup
            type="single"
            variant="outline"
            size="sm"
            className="reply-bar-quote"
            aria-label={replyBar.label}
            value={draft.quote}
            onValueChange={(mode) => {
              const choice = replyBar.choices.find((option) => option.mode === mode)
              if (choice !== undefined) {
                change({ quote: choice.mode })
              }
            }}
          >
            {replyBar.choices.map((choice) => (
              <ToggleGroupItem key={choice.mode} value={choice.mode} title={choice.hint}>
                {choice.label}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
          <button type="button" className="icon-button" aria-label={replyBar.cancel} title={replyBar.cancelHint} onClick={() => change({ replyTo: null })}>
            <X size={16} aria-hidden />
          </button>
        </div>
      )}
      {listing !== null && mention !== null && (
        <MentionList
          id={mentionListId}
          mentions={listing}
          active={activeMention}
          stem={mention.stem}
          loading={members.state === "loading" && members.list === undefined}
          onPick={pickMention}
          onPoint={(index) => setPointed({ key: mentionKey, index })}
        />
      )}
      <div className="composer-row">
        <textarea
          ref={input}
          rows={1}
          value={draft.text}
          placeholder={panel.placeholder}
          aria-label={panel.label}
          aria-invalid={refusal !== null}
          aria-describedby={refusal !== null ? `composer-refusal-${buffer.id}` : undefined}
          role={server ? undefined : "combobox"}
          aria-autocomplete={server ? undefined : "list"}
          aria-expanded={server ? undefined : listing !== null && listing.hits.length > 0}
          aria-controls={listing !== null && listing.hits.length > 0 ? mentionListId : undefined}
          aria-activedescendant={activeMention >= 0 ? `${mentionListId}-${activeMention}` : undefined}
          enterKeyHint="send"
          autoComplete="off"
          data-1p-ignore=""
          data-lpignore="true"
          data-bwignore=""
          data-form-type="other"
          autoCapitalize={server ? "off" : "sentences"}
          autoCorrect={server ? "off" : undefined}
          spellCheck={!server}
          onChange={(event) => {
            completion.current = null
            setRefusal(null)
            setCaret(event.target.selectionStart)
            if (mentionAt(event.target.value, event.target.selectionStart) === null) {
              setDismissed(null)
            }
            change({ text: event.target.value })
          }}
          onSelect={(event) => setCaret(event.currentTarget.selectionStart)}
          onFocus={(event) => {
            setFocused(true)
            setCaret(event.currentTarget.selectionStart)
          }}
          onBlur={() => setFocused(false)}
          onKeyDown={onKeyDown}
        />
        <button type="submit" className="send" disabled={panel.disabled} aria-label={panel.action} title={panel.hint}>
          <SendHorizontal size={18} aria-hidden />
        </button>
      </div>
      {refused}
      {panel.note !== null && (
        <p className="composer-note" role="status">
          {panel.note}
        </p>
      )}
    </form>
  )
}
