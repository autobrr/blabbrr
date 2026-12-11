import { CornerDownRight } from "lucide-react"

import type { Pending } from "@/core/timeline"

import { clockTime } from "../kit"

type Props = {
  readonly pending: Pending
  readonly nick: string
  readonly onResend: (tag: string) => void
  readonly onEdit: (pending: Pending) => void
  readonly onDiscard: (tag: string) => void
}

const notes = {
  sending: "Sending",
  waiting: "Waiting for the connection. This sends by itself.",
  sent: "",
  failed: "Not sent",
} as const satisfies Record<Pending["status"], string>

export function PendingRow({ pending, nick, onResend, onEdit, onDiscard }: Props) {
  const note = pending.status === "failed" && pending.error !== undefined ? `Not sent: ${pending.error}` : notes[pending.status]
  return (
    <article className="row" data-row={`p${pending.tag}`} data-lead="" data-self="" data-pending={pending.status}>
      <time>{clockTime(pending.ts)}</time>
      <span className="nick">{nick}</span>
      <div className="body">
        {pending.reply !== undefined && (
          <span className="reply-context" data-certainty="explicit">
            <CornerDownRight size={13} aria-hidden />
            <span className="reply-nick">{pending.reply.nick}</span>
            <span className="reply-snippet">{pending.reply.snippet}</span>
          </span>
        )}
        <p className="text">{pending.text}</p>
        {note !== "" && (
          <p className="pending-note" role={pending.status === "failed" ? "alert" : "status"}>
            <span>{note}</span>
            {pending.status === "failed" && (
              <>
                <button type="button" onClick={() => onResend(pending.tag)}>
                  Try again
                </button>
                <button type="button" onClick={() => onEdit(pending)}>
                  Edit
                </button>
                <button type="button" onClick={() => onDiscard(pending.tag)}>
                  Discard
                </button>
              </>
            )}
          </p>
        )}
      </div>
    </article>
  )
}
