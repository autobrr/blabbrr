import { memo, useMemo } from "react"

import type { NickFinder } from "@/core/roster"
import type { Chunk } from "@/core/timeline"
import type { Message, MessageId, StatusMode } from "@/protocol"

import { dayLabel } from "../kit"
import { MessageRow } from "./MessageRow"
import { buildRows, statusLine, statusSummary } from "@/core/presentation"

type Props = {
  readonly chunk: Chunk
  readonly previous: Message | null
  readonly divider: MessageId | null
  readonly flash: MessageId | null
  readonly now: number
  readonly statusMode: StatusMode
  readonly nicks: NickFinder
  readonly onReply: (message: Message) => void
  readonly onJump: (id: MessageId) => void
}

export const ChunkView = memo(function ChunkView({ chunk, previous, divider, flash, now, statusMode, nicks, onReply, onJump }: Props) {
  const rows = useMemo(() => buildRows(chunk.messages, previous, divider, statusMode), [chunk.messages, previous, divider, statusMode])
  return (
    <div className="chunk">
      {rows.map((row) => {
        switch (row.kind) {
          case "day":
            return (
              <div key={row.key} className="day-break" data-row={row.key}>
                <span>{dayLabel(row.ts, now)}</span>
              </div>
            )
          case "unread":
            return (
              <div key={row.key} className="unread-break" data-row={row.key} data-unread-line>
                <span>New since you were last here</span>
              </div>
            )
          case "status":
            return row.messages.length === 1 ? (
              <div key={row.key} className="row row-event" data-row={row.key}>
                <p className="body">{statusLine(row.messages[0])}</p>
              </div>
            ) : (
              <details key={row.key} className="row row-event status-fold" data-row={row.key}>
                <summary className="body">{statusSummary(row.messages)}</summary>
                <ul>
                  {row.messages.map((message) => (
                    <li key={message.id}>{statusLine(message)}</li>
                  ))}
                </ul>
              </details>
            )
          case "message":
            return (
              <MessageRow
                key={row.key}
                message={row.message}
                lead={row.lead}
                showReply={row.showReply}
                flash={flash === row.message.id}
                nicks={nicks}
                onReply={onReply}
                onJump={onJump}
              />
            )
          default:
            return row satisfies never
        }
      })}
    </div>
  )
})
