import { useQuery } from "@tanstack/react-query"
import { CornerDownRight, Paperclip, SendHorizontal, X } from "lucide-react"
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react"

import { closedEmojiAt, emojiAt, type EmojiAction, completeNick, completionNames, insertMention, composerPanel, composerPaste, draftReply, replyBar, replyExplanation, mentionAt, mentionTrigger, activeMention, createMentionPicker, steerMention, type MentionPoint, recentSpeakers, replyTarget, type Completion, type ComposerUploads } from "@/core/presentation"
import type { Timeline } from "@/core/timeline"
import { type Buffer, type NetworkStatus } from "@/protocol"

import { applePlatform, stored, useLookups, useSession, useSessionState } from "../kit"
import type { Members } from "../members"
import { Button, ToggleGroup, ToggleGroupItem } from "../primitives"
import { type createDrafts, type DraftState, useDraft } from "./drafts"
import { EmojiPicker } from "./EmojiPicker"
import { MentionList } from "./MentionList"
import { useEmojiCatalog } from "./useEmojiCatalog"

const recentEmoji = stored<readonly string[]>("blabbrr.recentEmoji", value =>
  Array.isArray(value) ? value.filter(entry => typeof entry === "string").slice(0, 32) : [], [])

type PendingEmoji = { room: number; at: number } & (
  | { kind: "input"; text: string }
  | { kind: "send" | "Enter" | "Tab"; draft: DraftState }
)

type Props = {
  readonly drafts: ReturnType<typeof createDrafts>
  readonly buffer: Buffer
  readonly members: Members
  readonly network: NetworkStatus | null
  readonly timeline: Timeline | null
  readonly onSetupUploads?: () => void
  readonly uploads: ComposerUploads
}

export function Composer({ drafts, buffer, members, network, timeline, uploads, onSetupUploads }: Props) {
  const lookups = useLookups()
  const session = useSession()
  const preferences = useSessionState(state => state.preferences)
  const recent = recentEmoji.useValue()
  const [composing, setComposing] = useState(false)
  const { draft, input, picker, change, clear, running, refusal } = useDraft(drafts, buffer.id)
  const completion = useRef<Completion | null>(null)
  const caretTo = useRef<number | null>(null)
  const replacement = useRef<HTMLInputElement>(null)
  const emojiButton = useRef<HTMLButtonElement>(null)
  const [caret, setCaret] = useState(0)
  const [focused, setFocused] = useState(false)
  const [pointed, setPointed] = useState<MentionPoint | null>(null)
  const [dismissed, setDismissed] = useState<string | null>(null)
  const mentionListId = useId()
  const replyTo = draft.replyTo
  const bar = replyBar(replyTo)

  const plan = useQuery({
    queryKey: ["reply-plan", replyTo?.to, draft.quote],
    queryFn: ({ signal }) => lookups.replyPlan(replyTo?.to ?? 0, draft.quote, signal),
    enabled: replyTo !== null && !replyTo.audienceUnknown,
    staleTime: 15_000,
    retry: false,
  })
  const explanation = replyExplanation(plan.data?.prefix)

  useEffect(() => drafts.onCaret(setCaret), [drafts])

  useLayoutEffect(() => {
    const field = input.current
    if (field === null) return
    const at = caretTo.current ?? drafts.takeCaret(buffer.id, field.value)
    if (at !== null) {
      caretTo.current = null
      field.setSelectionRange(at, at)
    }
  })

  const candidate = focused && !composing && buffer.kind !== "server" && draft.text.includes(":")
  const token = candidate && emojiAt(draft.text, caret)
  const closed = candidate && closedEmojiAt(draft.text, caret)
  const { data: catalog, isFetching } = useEmojiCatalog(Boolean(token || closed))
  const pending = useRef<PendingEmoji | null>(null)
  const [mentions] = useState(createMentionPicker)
  const listing = focused && !composing ? mentions(
    buffer, { text: draft.text, caret, dismissed }, timeline, members.list, network?.nick ?? "", members.state === "loading", recent, preferences.emojiTone, catalog,
  ) : null
  const selected = activeMention(listing, pointed)

  useEffect(() => {
    if (replyTo !== null) {
      input.current?.focus()
    }
  }, [input, replyTo])

  const resumeTyping = useCallback(() => {
    if (window.matchMedia("(hover: hover) and (pointer: fine)").matches) {
      input.current?.focus({ preventScroll: true })
    }
  }, [input])

  useEffect(() => {
    if (drafts.takeTyping()) input.current?.focus({ preventScroll: true })
    else resumeTyping()
  }, [buffer.id, drafts, input, resumeTyping])

  const panel = composerPanel(buffer, network, draft.text, running, uploads, replyTo)
  useLayoutEffect(() => drafts.restoreSelection(buffer.id), [drafts, buffer.id, panel.kind])

  const emoji = (action: EmojiAction, text = draft.text, at = caret) => {
    if (panel.kind !== "write" || panel.server) return null
    const next = drafts.emoji(buffer.id, text, at, action, preferences, recent, catalog)
    if (next?.recent) recentEmoji.write(next.recent)
    return next
  }

  const placeCaret = (text: string, at: number) => {
    if (input.current?.value === text) {
      input.current.setSelectionRange(at, at)
    } else {
      caretTo.current = at
    }
  }

  const applyEmoji = (action: EmojiAction, text = draft.text, at = caret) => {
    const next = emoji(action, text, at)
    if (!next) return false
    completion.current = null
    setPointed(null)
    setDismissed(null)
    placeCaret(next.text, next.caret)
    change({ text: next.text })
    setCaret(next.caret)
    return true
  }

  const submit = (text?: string) => {
    if (panel.kind !== "write" || panel.disabled) return
    const waiting = pending.current
    if (waiting?.kind === "send") return
    if (waiting?.kind === "input" && !catalog && isFetching) {
      pending.current = { kind: "send", draft, room: waiting.room, at: waiting.at }
      return
    }
    resumeTyping()
    completion.current = null
    void drafts.commands.submit(buffer, network, {
      text: text ?? emoji({ kind: "send" })?.text ?? draft.text, quote: draft.quote, replyTo: replyTo ?? undefined,
    }, clear)
  }

  const complete = (text: string, at: number) => {
    const names = completionNames(recentSpeakers(timeline), members.list)
    const next = completeNick(text, at, names, completion.current)
    if (!next) return false
    completion.current = next
    placeCaret(next.text, next.caret)
    change({ text: next.text })
    return true
  }

  useLayoutEffect(() => {
    const waiting = pending.current
    if (!waiting) return
    const shortcut = waiting.kind === "Enter" || waiting.kind === "Tab"
    const changed = waiting.kind === "input" ? waiting.text !== draft.text : waiting.draft !== draft
    if ((shortcut && !focused) || composing || waiting.room !== buffer.id || changed || waiting.at !== caret || panel.kind !== "write") {
      pending.current = null
      return
    }
    if (!catalog && isFetching) return
    pending.current = null
    if (!catalog) return
    if (waiting.kind === "send") submit(emoji({ kind: "input" })?.text ?? draft.text)
    else if (waiting.kind === "input") applyEmoji({ kind: "input" })
    else if (listing) {
      const action = steerMention(listing, selected, waiting.kind, true)
      if (action?.kind === "emoji") applyEmoji({ kind: "pick", base: action.base })
    } else if (waiting.kind === "Enter") submit()
    else if (!complete(draft.text, caret)) emojiButton.current?.focus({ preventScroll: true })
  })

  const refused = refusal !== null && (
    <p id={`composer-refusal-${buffer.id}`} className="composer-refusal" role="alert">
      {refusal}
    </p>
  )

  const transfer = panel.transfer
  const status = transfer && (
    <div className="upload-status" data-failed={transfer.attempt !== null}>
      <p className="composer-note" role="status">
        {transfer.compact ? (
          <>
            <span className="upload-compact">{transfer.compact}</span>
            <span className="upload-wide">{transfer.note}</span>
          </>
        ) : transfer.note}
      </p>
      {transfer.retry && (
        <>
          <input key={transfer.attempt} ref={replacement} type="file" hidden onChange={({ currentTarget }) => {
            const file = currentTarget.files?.[0]
            if (file) void drafts.attach(buffer.id, [file], transfer.attempt)
            currentTarget.value = ""
            resumeTyping()
          }} />
          <button type="button" className="upload-retry" onClick={() => replacement.current?.click()}>{transfer.retry}</button>
        </>
      )}
      <button type="button" className="icon-button" aria-label={transfer.stop} title={transfer.stop} onClick={() => {
        session.cancelUpload(buffer.id)
        resumeTyping()
      }}>
        <X size={16} aria-hidden />
      </button>
    </div>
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
          onClick={() => void drafts.commands.submit(buffer, network, null, clear)}
        >
          {panel.action}
        </Button>
        {refused}
        {status}
      </div>
    )
  }

  const { server } = panel
  const pickMention = (nick: string, base?: string) => {
    if (base) {
      applyEmoji({ kind: "pick", base })
      input.current?.focus({ preventScroll: true })
      return
    }
    const mention = mentionAt(draft.text, caret)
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

  const steerMentions = (event: KeyboardEvent<HTMLTextAreaElement>, plain: boolean): boolean => {
    if (!listing) return false
    const action = steerMention(listing, selected, event.key, plain, pointed)
    if (!action) return false
    switch (action.kind) {
      case "dismiss": setDismissed(mentionTrigger(draft.text, caret)); break
      case "point": setPointed(action); break
      case "pick": pickMention(action.nick); break
      case "emoji": pickMention("", action.base); break
    }
    return true
  }

  const stepReply = (direction: -1 | 1) => {
    const next = replyTarget(recentSpeakers(timeline), replyTo?.to ?? null, direction)
    if (next !== undefined) change({ replyTo: next === null ? null : draftReply(next) })
  }

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (composing || event.nativeEvent.isComposing || (event.key === "Escape" && event.shiftKey)) {
      return
    }
    if (event.key === "Backspace" && !event.altKey && !event.metaKey && !event.ctrlKey &&
        event.currentTarget.selectionStart === event.currentTarget.selectionEnd && applyEmoji({ kind: "undo" })) {
      event.preventDefault()
      return
    }
    const touchTab = event.key === "Tab" && Boolean(token) && window.matchMedia("(pointer: coarse)").matches
    const plain = (!event.shiftKey || touchTab) && !event.altKey && !event.ctrlKey && !event.metaKey
    if (token && isFetching && !catalog && mentionTrigger(draft.text, caret) !== dismissed) {
      if (event.key === "Escape" && pending.current) {
        event.preventDefault()
        pending.current = null
        setDismissed(mentionTrigger(draft.text, caret))
        return
      }
      if (plain && (event.key === "Tab" || event.key === "Enter")) {
        event.preventDefault()
        pending.current = { room: buffer.id, draft, at: caret, kind: event.key }
        return
      }
    }
    if (steerMentions(event, plain)) {
      event.preventDefault()
      return
    }
    const field = event.currentTarget
    if ((event.key === "ArrowUp" || event.key === "ArrowDown") && !event.altKey && !event.ctrlKey && !event.shiftKey && !event.metaKey &&
        field.selectionStart === field.selectionEnd && field.selectionEnd === field.value.length && field.scrollHeight <= field.clientHeight + 1) {
      const text = drafts.commands.recall(buffer.id, field.value, event.key === "ArrowUp" ? -1 : 1)
      if (text !== null) {
        event.preventDefault()
        completion.current = null
        setDismissed(mentionTrigger(text, text.length))
        placeCaret(text, text.length)
        drafts.change(buffer.id, { text }, true)
        setCaret(text.length)
        return
      }
    }
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault()
      submit()
    } else if (event.key === "Tab" && !event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey) {
      if (complete(field.value, field.selectionStart)) event.preventDefault()
    } else if (event.key === "Escape" && replyTo !== null) {
      event.preventDefault()
      change({ replyTo: null })
    } else if ((event.key === "ArrowUp" || event.key === "ArrowDown") && !event.altKey && !event.shiftKey &&
        (applePlatform ? event.metaKey && !event.ctrlKey && field.value === "" : event.ctrlKey && !event.metaKey)) {
      event.preventDefault()
      stepReply(event.key === "ArrowUp" ? -1 : 1)
    }
  }

  return (
    <form
      className="composer"
      onSubmit={(event) => {
        event.preventDefault()
        submit()
      }}
    >
      {replyTo !== null && (
        <div className="reply-bar">
          <CornerDownRight size={15} aria-hidden />
          <div className="reply-bar-main">
            <p className="reply-bar-target">
              {bar.target} <strong>{replyTo.nick}</strong>
              <span>{replyTo.snippet}</span>
            </p>
            {panel.blocked === null ? (
              <p className="reply-bar-plan" aria-live="polite">
                {explanation === null ? (
                  " "
                ) : (
                  <>
                    {explanation.before}<code>{explanation.prefix}</code>{explanation.after}
                  </>
                )}
              </p>
            ) : (
              <p className="reply-bar-blocked" role="alert">{panel.blocked}</p>
            )}
          </div>
          {panel.blocked === null && (
            <ToggleGroup
              type="single"
              variant="outline"
              size="sm"
              className="reply-bar-quote"
              aria-label={bar.label}
              value={draft.quote}
              onValueChange={(mode) => {
                const choice = bar.choices.find((option) => option.mode === mode)
                if (choice !== undefined) {
                  change({ quote: choice.mode })
                }
              }}
            >
              {bar.choices.map((choice) => (
                <ToggleGroupItem key={choice.mode} value={choice.mode} title={choice.hint} onClick={resumeTyping}>
                  {choice.label}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          )}
          <button type="button" className="icon-button" aria-label={bar.cancel} title={bar.cancelHint} onClick={() => {
            change({ replyTo: null })
            resumeTyping()
          }}>
            <X size={16} aria-hidden />
          </button>
        </div>
      )}
      {listing !== null && (
        <MentionList
          id={mentionListId}
          mentions={listing}
          active={selected}
          onPick={pickMention}
          onPoint={(index) => setPointed({ key: listing.key, index })}
        />
      )}
      <div className="composer-row">
        {panel.attach !== null && (
          <>
            <input
              ref={picker}
              type="file"
              multiple
              hidden
              tabIndex={-1}
              onChange={({ currentTarget }) => {
                void drafts.attach(buffer.id, [...(currentTarget.files ?? [])], undefined, true)
                currentTarget.value = ""
                resumeTyping()
              }}
            />
            <button type="button" className="icon-button attach" aria-label={panel.attach.label} title={panel.attach.hint} onClick={() => panel.attach && "setup" in panel.attach ? onSetupUploads?.() : session.attachmentMenu(true)}>
              <Paperclip size={18} aria-hidden />
            </button>
          </>
        )}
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
          aria-busy={isFetching || undefined}
          aria-expanded={server ? undefined : listing !== null && listing.options.length > 0}
          aria-controls={listing !== null && listing.options.length > 0 ? mentionListId : undefined}
          aria-activedescendant={selected >= 0 ? `${mentionListId}-${selected}` : undefined}
          enterKeyHint="send"
          autoComplete="off"
          data-1p-ignore=""
          data-lpignore="true"
          data-bwignore=""
          data-form-type="other"
          autoCapitalize={server ? "off" : "sentences"}
          autoCorrect={server ? "off" : undefined}
          spellCheck={!server}
          onPasteCapture={({ currentTarget }) => {
            window.addEventListener("beforeinput", (event) => {
              if (event.inputType === "insertFromPaste" && event.target !== currentTarget) event.preventDefault()
            }, { capture: true, once: true, signal: AbortSignal.timeout(0) })
          }}
          onPaste={(event) => {
            if (server) return
            const paste = composerPaste({ files: [...event.clipboardData.files], text: event.clipboardData.getData("text/plain") })
            if (paste.kind === "text") return
            event.preventDefault()
            void drafts.attach(buffer.id, paste.files)
          }}
          onCompositionStart={() => setComposing(true)}
          onCompositionEnd={() => setComposing(false)}
          onChange={(event) => {
            const native = event.nativeEvent as InputEvent
            if (!composing && !native.isComposing && native.inputType === "deleteContentBackward" &&
                event.target.selectionStart < caret && applyEmoji({ kind: "undo" })) return
            const kind = composing || native.isComposing ? "composition" : ["insertText", "insertLineBreak", "insertParagraph"].includes(native.inputType) ? "input" : "paste"
            const { value: text, selectionStart: at } = event.target
            pending.current = !catalog && kind === "input" && closedEmojiAt(text, at) ? { room: buffer.id, text, at, kind } : null
            if (applyEmoji({ kind }, text, at)) return
            setPointed(null)
            completion.current = null
            setCaret(event.target.selectionStart)
            if (dismissed && mentionTrigger(text, at) !== dismissed) {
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
        {!server && <EmojiPicker key={buffer.id} input={input} trigger={emojiButton} recent={recent} tone={preferences.emojiTone}
          onPick={(base, start, end) => applyEmoji({ kind: "insert", base, start }, draft.text, end)} />}
        <button type="submit" className="send" disabled={panel.disabled} aria-label={panel.action} title={panel.hint}>
          <SendHorizontal size={18} aria-hidden />
        </button>
      </div>
      {refused}
      {panel.override && (
        <div className="upload-status">
          <p className="composer-note" role="status">{panel.override.note}</p>
          <button type="button" className="upload-retry" onClick={() => {
            session.imageMode(null)
            resumeTyping()
          }}>{panel.override.cancel}</button>
        </div>
      )}
      {status ?? (panel.note !== null && (
        <p className="composer-note" role="status">
          {panel.note}
        </p>
      ))}
    </form>
  )
}
