import { useQuery } from "@tanstack/react-query"
import { CornerDownRight, SendHorizontal, X } from "lucide-react"
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from "react"

import { messagesOf, type Timeline } from "@/core/timeline"
import { isConversational, type Buffer, type Member, type NetworkStatus, type QuoteMode } from "@/protocol"

import { useLookups, useSession } from "../kit"
import { useMembers } from "../members"
import { Button, ToggleGroup, ToggleGroupItem } from "../primitives"
import { isCommand } from "@/core/presentation"
import { completeNick, type Completion } from "./completion"
import { useDraft } from "./drafts"
import { insertMention, mentionAt, rankMentions } from "./mention"
import { MentionList } from "./MentionList"

type Props = { readonly buffer: Buffer; readonly network: NetworkStatus | null; readonly timeline: Timeline | null }

const quoteChoices: ReadonlyArray<{ mode: QuoteMode; label: string; hint: string }> = [
  { mode: "auto", label: "Auto", hint: "Quote only when the message is far up" },
  { mode: "always", label: "Quote", hint: "Always include a short quote" },
  { mode: "never", label: "Name only", hint: "Only put the nick in front" },
]

const waitingPhases = {
  connecting: "is connecting",
  authenticating: "is signing in",
  joining: "is joining channels",
  waiting: "is reconnecting",
} as const

export function Composer({ buffer, network, timeline }: Props) {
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

  const members = useMembers(buffer)
  const plan = useQuery({
    queryKey: ["reply-plan", replyTo?.id, draft.quote],
    queryFn: ({ signal }) => lookups.replyPlan(replyTo?.id ?? 0, draft.quote, signal),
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

  const speakers = useMemo(() => {
    const recent = timeline === null ? [] : messagesOf(timeline)
    return recent.filter((message) => isConversational(message.kind) && !message.self).reverse()
  }, [timeline])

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

  const phase = network?.phase ?? "connecting"
  const stopped = phase === "stopped"
  const waiting = phase === "ready" || phase === "stopped" ? null : waitingPhases[phase]
  const server = buffer.kind === "server"
  const networkName = network?.name ?? "This network"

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

  if (stopped || buffer.closed) {
    return (
      <div className="composer-off">
        <p className="composer-note">{stopped ? `${networkName} is disconnected.` : `You left ${buffer.name}.`}</p>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={running}
          onClick={() => void (stopped ? runCommand("", () => session.setConnected(buffer.network, true)) : runCommand(`/join ${buffer.name}`))}
        >
          {stopped ? "Connect" : "Join again"}
        </Button>
        {refused}
      </div>
    )
  }

  const submit = async () => {
    const text = draft.text
    if (text.trim() === "" || running) {
      return
    }
    completion.current = null
    if (server || isCommand(text)) {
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
    const current = replyTo === null ? -1 : speakers.findIndex((message) => message.id === replyTo.id)
    const next = speakers[Math.max(current - direction, 0)]
    if (direction === 1 && current <= 0) {
      change({ replyTo: null })
    } else if (next !== undefined) {
      change({ replyTo: next })
    }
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
      const names = [...speakers.map((message) => message.nick), ...(members.list ?? []).map((member) => member.nick)]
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
              Replying to <strong>{replyTo.nick}</strong>
              <span>{replyTo.reply?.body ?? replyTo.text}</span>
            </p>
            <p className="reply-bar-plan" aria-live="polite">
              {plan.data === undefined ? (
                " "
              ) : (
                <>
                  The channel sees <code>{plan.data.prefix}</code> before your text.
                </>
              )}
            </p>
          </div>
          <ToggleGroup
            type="single"
            variant="outline"
            size="sm"
            className="reply-bar-quote"
            aria-label="How to point at the message"
            value={draft.quote}
            onValueChange={(mode) => {
              const choice = quoteChoices.find((option) => option.mode === mode)
              if (choice !== undefined) {
                change({ quote: choice.mode })
              }
            }}
          >
            {quoteChoices.map((choice) => (
              <ToggleGroupItem key={choice.mode} value={choice.mode} title={choice.hint}>
                {choice.label}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
          <button type="button" className="icon-button" aria-label="Stop replying" title="Stop replying (Esc)" onClick={() => change({ replyTo: null })}>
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
          placeholder={server ? "Type a command, like /join" : `Message ${buffer.name}`}
          aria-label={server ? `Command for ${networkName}` : `Message ${buffer.name}`}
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
        <button type="submit" className="send" disabled={running || draft.text.trim() === ""} aria-label={server ? "Run command" : "Send message"} title="Send (Enter)">
          <SendHorizontal size={18} aria-hidden />
        </button>
      </div>
      {refused}
      {waiting !== null && (
        <p className="composer-note" role="status">
          {network?.name ?? "The network"} {waiting}. What you send now goes out when it is back.
        </p>
      )}
    </form>
  )
}
