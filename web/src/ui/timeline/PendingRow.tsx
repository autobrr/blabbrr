import { CornerDownRight } from "lucide-react"

import { delivery } from "@/core/presentation"
import type { Pending } from "@/core/timeline"

import { clockTime } from "../kit"

type Props = {
  readonly pending: Pending
  readonly nick: string
  readonly onResend: (tag: string) => void
  readonly onEdit: (pending: Pending) => void
  readonly onDiscard: (tag: string) => void
}

export function PendingRow({ pending, nick, onResend, onEdit, onDiscard }: Props) {
  const state = delivery(pending)
  const run = {
    retry: () => onResend(pending.tag),
    edit: () => onEdit(pending),
    discard: () => onDiscard(pending.tag),
  }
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
        {state.status !== "sent" && (
          <p className="pending-note" role={state.status === "failed" ? "alert" : "status"}>
            <span>{state.note}</span>
            {state.actions?.map(({ command, label }) => (
              <button key={command} type="button" onClick={run[command]}>{label}</button>
            ))}
          </p>
        )}
      </div>
    </article>
  )
}
