import { useQuery } from "@tanstack/react-query"
import { CornerDownRight, Paperclip, SendHorizontal, X } from "lucide-react"
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react"

import { completeNick, completionNames, insertMention, composerPanel, composerPaste, draftReply, replyBar, replyExplanation, mentionAt, activeMention, createMentionPicker, steerMention, type MentionPoint, recentSpeakers, replyTarget, type Completion, type UploadProgress } from "@/core/presentation"
import type { Timeline } from "@/core/timeline"
import { type Buffer, type NetworkStatus } from "@/protocol"

import { useLookups, useSession } from "../kit"
import type { Members } from "../members"
import { Button, ToggleGroup, ToggleGroupItem } from "../primitives"
import { type createDrafts, useDraft } from "./drafts"
import { MentionList } from "./MentionList"

type Props = {
  readonly drafts: ReturnType<typeof createDrafts>
  readonly buffer: Buffer
  readonly members: Members
  readonly network: NetworkStatus | null
  readonly timeline: Timeline | null
  readonly onSetupUploads?: () => void
  readonly uploads: { readonly limit: number; readonly progress: UploadProgress | null }
}

export function Composer({ drafts, buffer, members, network, timeline, uploads, onSetupUploads }: Props) {
  const lookups = useLookups()
  const session = useSession()
  const { draft, input, picker, change, clear, running, refusal } = useDraft(drafts, buffer.id)
  const completion = useRef<Completion | null>(null)
  const caretTo = useRef<number | null>(null)
  const replacement = useRef<HTMLInputElement>(null)
  const [caret, setCaret] = useState(0)
  const [focused, setFocused] = useState(false)
  const [pointed, setPointed] = useState<MentionPoint | null>(null)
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

  const [mentions] = useState(createMentionPicker)
  const listing = focused ? mentions(
    buffer, { text: draft.text, caret, dismissed }, timeline, members.list, network?.nick ?? "", members.state === "loading",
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

  useEffect(resumeTyping, [buffer.id, resumeTyping])

  const panel = composerPanel(buffer, network, draft.text, running, uploads)
  useLayoutEffect(() => drafts.restoreSelection(buffer.id), [drafts, buffer.id, panel.kind])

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
  const submit = () => {
    if (panel.disabled) return
    resumeTyping()
    completion.current = null
    void drafts.commands.submit(buffer, network, { text: draft.text, quote: draft.quote, replyTo: replyTo ?? undefined }, clear)
  }

  const placeCaret = (text: string, at: number) => {
    if (input.current?.value === text) {
      input.current.setSelectionRange(at, at)
    } else {
      caretTo.current = at
    }
  }

  const pickMention = (nick: string) => {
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

  const steerMentions = (event: KeyboardEvent<HTMLTextAreaElement>): boolean => {
    if (!listing) return false
    const plain = !event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey
    const action = steerMention(listing, selected, event.key, plain, pointed)
    if (!action) return false
    switch (action.kind) {
      case "dismiss": setDismissed(action.start); break
      case "point": setPointed(action); break
      case "pick": pickMention(action.nick); break
    }
    return true
  }

  const stepReply = (direction: -1 | 1) => {
    const next = replyTarget(recentSpeakers(timeline), replyTo?.to ?? null, direction)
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
    const field = event.currentTarget
    if ((event.key === "ArrowUp" || event.key === "ArrowDown") && !event.altKey && !event.ctrlKey && !event.shiftKey && !event.metaKey &&
        field.selectionStart === field.selectionEnd && field.selectionEnd === field.value.length && field.scrollHeight <= field.clientHeight + 1) {
      const text = drafts.commands.recall(buffer.id, field.value, event.key === "ArrowUp" ? -1 : 1)
      if (text !== null) {
        event.preventDefault()
        completion.current = null
        setDismissed(mentionAt(text, text.length)?.start ?? null)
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
      const names = completionNames(recentSpeakers(timeline), members.list)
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
    } else if (event.altKey && !event.shiftKey && event.key === "ArrowUp") {
      event.preventDefault()
      stepReply(-1)
    } else if (event.altKey && !event.shiftKey && event.key === "ArrowDown") {
      event.preventDefault()
      stepReply(1)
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
              {replyBar.target} <strong>{replyTo.nick}</strong>
              <span>{replyTo.snippet}</span>
            </p>
            <p className="reply-bar-plan" aria-live="polite">
              {explanation === null ? (
                " "
              ) : (
                <>
                  {explanation.before}<code>{explanation.prefix}</code>{explanation.after}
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
              <ToggleGroupItem key={choice.mode} value={choice.mode} title={choice.hint} onClick={resumeTyping}>
                {choice.label}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
          <button type="button" className="icon-button" aria-label={replyBar.cancel} title={replyBar.cancelHint} onClick={() => {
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
          onChange={(event) => {
            setPointed(null)
            completion.current = null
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
