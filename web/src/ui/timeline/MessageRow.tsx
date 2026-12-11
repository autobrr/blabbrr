import { Check, Copy, CornerDownRight, Reply } from "lucide-react"
import { memo, useEffect, useState, type CSSProperties } from "react"

import type { NickFinder } from "@/core/roster"
import type { Message, MessageId } from "@/protocol"

import { ActionMenu, clockTime, fullTime, nickHue, RoleSymbol, showFailure, useSession } from "../kit"
import { LinkPreview } from "../previews"
import { relayActions } from "./relay"
import { statusLine } from "./rows"
import { firstLink, quoteCut } from "./styled"
import { messageText } from "./text"

type Props = {
  readonly message: Message
  readonly lead: boolean
  readonly showReply: boolean
  readonly flash: boolean
  readonly nicks: NickFinder
  readonly onReply: (message: Message) => void
  readonly onJump: (id: MessageId) => void
}

const copiedMs = 1400

function shownOf(message: Message, showReply: boolean): string {
  return (showReply ? message.reply?.body : undefined) ?? message.text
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
    before.message === after.message &&
    before.lead === after.lead &&
    before.showReply === after.showReply &&
    before.flash === after.flash &&
    before.onReply === after.onReply &&
    before.onJump === after.onJump &&
    sameNames(before, after)
  )
}

export const MessageRow = memo(function MessageRow({ message, lead, showReply, flash, nicks, onReply, onJump }: Props) {
  const session = useSession()
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) {
      return
    }
    const timer = setTimeout(() => setCopied(false), copiedMs)
    return () => clearTimeout(timer)
  }, [copied])

  const said = shownOf(message, showReply)
  const cut = quoteCut(said)
  const text = said.slice(cut)
  const reply = showReply ? message.reply : undefined
  const conversational = message.kind === "message" || message.kind === "action" || message.kind === "notice"
  const link = conversational ? firstLink(text) : null

  if (!conversational) {
    return (
      <div className="row row-event" data-row={`m${message.id}`} data-kind={message.kind}>
        <time dateTime={new Date(message.ts).toISOString()} title={fullTime(message.ts)}>
          {clockTime(message.ts)}
        </time>
        <p className="body">{statusLine(message)}</p>
      </div>
    )
  }

  const setRelay = (nick: string, relay: boolean) => {
    session.setRelay(message.buffer, nick, relay).catch((error: unknown) => showFailure(error, `blabbrr could not change how it reads ${nick}.`))
  }

  const copy = () => {
    navigator.clipboard.writeText(message.text).then(
      () => setCopied(true),
      () => setCopied(false),
    )
  }

  return (
    <article
      className="row"
      data-row={`m${message.id}`}
      data-kind={message.kind}
      data-lead={lead ? "" : undefined}
      data-self={message.self ? "" : undefined}
      data-highlight={message.highlight ? "" : undefined}
      data-flash={flash ? "" : undefined}
      data-quote={cut > 0 ? "" : undefined}
    >
      <time dateTime={new Date(message.ts).toISOString()} title={fullTime(message.ts)}>
        {clockTime(message.ts)}
      </time>
      <ActionMenu actions={relayActions(message, setRelay)}>
        <span className="nick" style={{ "--hue": nickHue(message.nick) } as CSSProperties}>
          <RoleSymbol role={message.role} />
          {message.nick}
          {message.via !== undefined && <span className="via">via {message.via}</span>}
        </span>
      </ActionMenu>
      <div className="body">
        {reply !== undefined && (
          <button
            type="button"
            className="reply-context"
            data-certainty={reply.certainty}
            title={reply.certainty === "addressed" ? "Probably a reply to this message. Jump to it." : "Jump to the message this replies to"}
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
          {messageText(message.text, message.style, text, nicks)}
        </p>
        {link !== null && <LinkPreview buffer={message.buffer} link={link} />}
      </div>
      <div className="row-actions">
        <button type="button" tabIndex={-1} aria-label={`Reply to ${message.nick}`} title="Reply" onClick={() => onReply(message)}>
          <Reply size={15} aria-hidden />
        </button>
        <button type="button" tabIndex={-1} className="copy" aria-label="Copy message text" title={copied ? "Copied" : "Copy text"} onClick={copy}>
          {copied ? <Check size={15} aria-hidden /> : <Copy size={15} aria-hidden />}
        </button>
      </div>
    </article>
  )
}, sameRow)
