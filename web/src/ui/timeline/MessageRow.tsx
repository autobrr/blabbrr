import { Check, Copy, CornerDownRight, Reply } from "lucide-react"
import { memo, useEffect, useRef, useState, type CSSProperties, type PointerEvent } from "react"

import type { Message, MessageId } from "@/protocol"

import { ActionMenuButton, clockTime, fullTime, messageMenu, nickHue, relayIcon, RoleSymbol, useSession } from "../kit"
import { LinkPreviews } from "../previews"
import { createCopyFeedback, layout, messageActions, type messageBody, messageLabels, sameMessageLayout, type MessageLayout } from "@/core/presentation"
import { messagePieces } from "./text"

const RelayMark = relayIcon(true)

function explainCutNick({ currentTarget: name }: PointerEvent<HTMLElement>, nick: string) {
  name.title = name.scrollWidth > name.clientWidth ? nick : ""
}

type Props = MessageLayout & {
  readonly flash: boolean
  readonly noHover: boolean
  readonly body: ReturnType<typeof messageBody>
  readonly onReply: (message: Message) => void
  readonly onJump: (id: MessageId) => void
}

function sameRow(before: Props, after: Props): boolean {
  return (
    sameMessageLayout(before, after) &&
    before.noHover === after.noHover &&
    before.flash === after.flash &&
    before.onReply === after.onReply &&
    before.onJump === after.onJump &&
    before.body === after.body
  )
}

export const MessageRow = memo(function MessageRow({ message, lead, showReply, flash, noHover, body, onReply, onJump }: Props) {
  const [visited, setVisited] = useState<"row" | "menu" | null>(null)
  const controls = noHover || visited !== null
  const visit = visited ? undefined : () => setVisited("row")
  const { context: reply, replyLabel } = messageActions(message, showReply)
  const actions = controls && (
    <div className="row-actions">
      <button type="button" tabIndex={noHover ? 0 : -1} aria-label={replyLabel} title={messageLabels.reply} onClick={() => onReply(message)}>
        <Reply size={15} aria-hidden />
      </button>
      {!noHover && <CopyMessage message={message} />}
      {noHover && visited !== "menu" ? (
        <button
          type="button"
          className="message-more"
          aria-haspopup="menu"
          aria-label={messageLabels.more}
          onClick={() => setVisited("menu")}
          onKeyDown={(event) => {
            if (event.key !== "ArrowDown") return
            event.preventDefault()
            setVisited("menu")
          }}
        />
      ) : (
        <MoreActions message={message} touch={noHover} initiallyOpen={visited === "menu"} />
      )}
    </div>
  )
  return (
    <article
      className="row"
      onPointerEnter={noHover ? undefined : visit}
      onFocus={visit}
      data-row={`m${message.id}`}
      data-kind={message.kind}
      data-lead={lead ? "" : undefined}
      data-self={message.self ? "" : undefined}
      data-bookmarked={message.bookmarked ? "" : undefined}
      data-highlight={message.highlight ? "" : undefined}
      data-flash={flash ? "" : undefined}
      data-quote={body.quote ? "" : undefined}
    >
      <time dateTime={new Date(message.ts).toISOString()} title={fullTime(message.ts)}>
        {clockTime(message.ts)}
      </time>
      <span className="nick" style={{ "--hue": nickHue(message.nick) } as CSSProperties} onPointerEnter={(event) => explainCutNick(event, message.nick)}>
        {message.via !== undefined && (
          <span className="via-mark" title={`via ${message.via}`}>
            <RelayMark aria-hidden />
          </span>
        )}
        <RoleSymbol role={message.role} />
        {message.nick}
        {message.via !== undefined && <span className="via">via {message.via}</span>}
      </span>
      <div className="body">
        {reply !== undefined && (
          <button
            type="button"
            className="reply-context"
            data-certainty={reply.certainty}
            title={reply.hint}
            disabled={reply.unavailable}
            onClick={() => onJump(reply.to)}
          >
            <CornerDownRight size={13} aria-hidden />
            <span className="reply-nick">{reply.nick}</span>
            <span className="reply-snippet">{reply.snippet}</span>
          </button>
        )}
        <p className="text">
          {body.inlineAuthor && (
            <span
              className="action-nick nick-ref"
              data-self={body.inlineAuthor.self ? "" : undefined}
              style={{ "--hue": nickHue(body.inlineAuthor.name) } as CSSProperties}
            >
              <RoleSymbol role={message.role} />
              {body.inlineAuthor.name}{" "}
            </span>
          )}
          {messagePieces(body)}
        </p>
        {body.previews.length > 0 && <LinkPreviews buffer={message.buffer} message={message.id} links={body.previews} />}
      </div>
      {actions}
    </article>
  )
}, sameRow)

function MoreActions({ message, touch, initiallyOpen }: {
  readonly message: Message
  readonly touch: boolean
  readonly initiallyOpen: boolean
}) {
  const session = useSession()
  return (
    <ActionMenuButton
      label={messageLabels.more}
      className="message-more"
      initiallyOpen={initiallyOpen}
      actions={messageMenu(session, message, touch)}
    />
  )
}

function CopyMessage({ message }: { readonly message: Message }) {
  const [copied, setCopied] = useState(false)
  const expiry = useRef<number | undefined>(undefined)
  const feedback = useRef<ReturnType<typeof createCopyFeedback> | null>(null)
  useEffect(() => () => {
    feedback.current?.clear()
    if (expiry.current !== undefined) clearTimeout(expiry.current)
  }, [])

  const copy = async () => {
    const copies = feedback.current ??= createCopyFeedback()
    const attempt = copies.begin(message.id)
    let accepted: boolean
    try {
      await navigator.clipboard.writeText(message.text)
      accepted = true
    } catch {
      accepted = false
    }
    const result = copies.finish(message.id, attempt, accepted)
    if (result === null) return
    if (expiry.current !== undefined) clearTimeout(expiry.current)
    setCopied(result)
    if (result) expiry.current = window.setTimeout(() => setCopied(false), layout.copiedMs)
  }

  return (
    <button type="button" tabIndex={-1} className="copy" aria-label={messageLabels.copy} title={copied ? messageLabels.copied : messageLabels.idle} onClick={() => void copy()}>
      {copied ? <Check size={15} aria-hidden /> : <Copy size={15} aria-hidden />}
    </button>
  )
}
