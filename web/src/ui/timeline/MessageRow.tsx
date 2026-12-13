import { Bookmark, BookmarkMinus, Check, Copy, CornerDownRight, Link, Mail, Reply } from "lucide-react"
import { memo, useEffect, useRef, useState, type CSSProperties } from "react"

import type { NickFinder } from "@/core/roster"
import type { Message, MessageId } from "@/protocol"

import { copyMessageLink, ActionMenuButton, clockTime, fullTime, nickHue, RoleSymbol, useSession } from "../kit"
import { LinkPreview } from "../previews"
import { createCopyFeedback, layout, messageActions, messageBody, messageLabels, sameMessageLayout, shownOf, type MessageLayout } from "@/core/presentation"
import { messagePieces } from "./text"

type Props = MessageLayout & {
  readonly flash: boolean
  readonly noHover: boolean
  readonly nicks: NickFinder
  readonly onReply: (message: Message) => void
  readonly onJump: (id: MessageId) => void
}

function sameNames(before: Props, after: Props): boolean {
  if (before.nicks === after.nicks) {
    return true
  }
  const was = before.nicks(shownOf(before.message, before.showReply))
  const now = after.nicks(shownOf(after.message, after.showReply))
  return (
    was.length === now.length &&
    was.every((hit, index) => {
      const other = now[index]
      return other !== undefined && other.from === hit.from && other.to === hit.to && other.nick === hit.nick && other.self === hit.self
    })
  )
}

function sameRow(before: Props, after: Props): boolean {
  return (
    sameMessageLayout(before, after) &&
    before.noHover === after.noHover &&
    before.flash === after.flash &&
    before.onReply === after.onReply &&
    before.onJump === after.onJump &&
    sameNames(before, after)
  )
}

export const MessageRow = memo(function MessageRow({ message, lead, showReply, flash, noHover, nicks, onReply, onJump }: Props) {
  const [visited, setVisited] = useState<"row" | "menu" | null>(null)
  const controls = noHover || visited !== null
  const visit = visited ? undefined : () => setVisited("row")
  const tools = messageActions(message, showReply)
  const { context: reply, replyLabel } = tools
  const body = messageBody(message, showReply, nicks)
  const link = body.links[0] ?? null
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
      <span className="nick" style={{ "--hue": nickHue(message.nick) } as CSSProperties}>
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
            onClick={() => onJump(reply.to)}
          >
            <CornerDownRight size={13} aria-hidden />
            <span className="reply-nick">{reply.nick}</span>
            <span className="reply-snippet">{reply.snippet}</span>
          </button>
        )}
        <p className="text">
          {message.kind === "action" && (
            <span className="action-nick">
              <RoleSymbol role={message.role} />
              {message.nick}{" "}
            </span>
          )}
          {messagePieces(body)}
        </p>
        {link !== null && <LinkPreview buffer={message.buffer} link={link} />}
      </div>
      {controls && (
        <div className="row-actions">
          <button type="button" tabIndex={-1} aria-label={replyLabel} title={messageLabels.reply} onClick={() => onReply(message)}>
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
            <MoreActions message={message} tools={tools} initiallyOpen={visited === "menu"} />
          )}
        </div>
      )}
    </article>
  )
}, sameRow)

function MoreActions({ message, tools, initiallyOpen }: {
  readonly message: Message
  readonly tools: ReturnType<typeof messageActions>
  readonly initiallyOpen: boolean
}) {
  const session = useSession()
  return (
    <ActionMenuButton
      label={messageLabels.more}
      className="message-more"
      initiallyOpen={initiallyOpen}
      actions={[[
        { label: tools.bookmark, icon: tools.save ? Bookmark : BookmarkMinus, run: () => session.bookmark(message.id, tools.save) },
        { label: messageLabels.link, icon: Link, run: () => void copyMessageLink(tools.link) },
        ...(tools.unread ? [{ label: tools.unread, icon: Mail, run: () => session.markUnread(message.buffer, message.id) }] : []),
      ]]}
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
