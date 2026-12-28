import { memo, useMemo, useState, type RefCallback } from "react"

import { trackNicks, type TranscriptNames } from "@/core/roster"
import type { Chunk } from "@/core/timeline"
import type { Message, MessageId, StatusMode } from "@/protocol"

import { clockTime, dayLabel, fullTime } from "../kit"
import { MarginMarks } from "./MarginMarks"
import { MessageRow } from "./MessageRow"
import { buildRows, messageBody, type MessageLayout } from "@/core/presentation"

type Props = {
  readonly chunk: Chunk
  readonly edge?: "older" | "newer"
  readonly previous: Message | null
  readonly divider: MessageId | null
  readonly flash: MessageId | null
  readonly noHover: boolean
  readonly now: number
  readonly statusMode: StatusMode
  readonly nicks: TranscriptNames
  readonly unreadRef?: RefCallback<HTMLDivElement> | undefined
  readonly onReply: (message: Message) => void
  readonly onJump: (id: MessageId) => void
}

type Rows = ReturnType<typeof buildRows>

const groupSize = 10

function rowGroups(messages: readonly Message[], rows: Rows) {
  const groups = new Map<number, Rows>()
  let start = 0
  let offset = 0
  for (const [index, row] of rows.entries()) {
    if (!("message" in row)) continue
    offset = messages.indexOf(row.message, offset)
    const key = Math.floor(offset / groupSize)
    const group = groups.get(key) ?? []
    group.push(...rows.slice(start, index + 1))
    groups.set(key, group)
    start = index + 1
  }
  return Array.from(groups)
}

function rememberHeight(chunk: HTMLDivElement | null) {
  if (!chunk || !("contentVisibility" in chunk.style) || typeof ResizeObserver === "undefined") return
  const observer = new ResizeObserver(([entry]) => {
    if (!entry || !entry.contentRect.height) return
    observer.disconnect()
    chunk.style.containIntrinsicBlockSize = `auto ${String(entry.contentRect.height)}px`
    chunk.style.contentVisibility = "auto"
  })
  observer.observe(chunk)
  return () => {
    observer.disconnect()
    chunk.style.removeProperty("content-visibility")
    chunk.style.removeProperty("contain-intrinsic-block-size")
  }
}

type NamedRow = Exclude<Rows[number], MessageLayout> | (Extract<Rows[number], MessageLayout> & { body: ReturnType<typeof messageBody> })
type NamedGroups = [number, NamedRow[]][]

function prepareGroups() {
  type Entry = {
    showReply: boolean
    body: ReturnType<typeof messageBody>
    unchanged: ReturnType<typeof trackNicks>["unchanged"]
  }
  const cached = new WeakMap<Message, Entry>()
  let last: { groups: ReturnType<typeof rowGroups>; visible: NamedGroups; used: Entry[] } | undefined
  return (groups: ReturnType<typeof rowGroups>, { index, self }: TranscriptNames) => {
    if (groups === last?.groups && last.used.every((entry) => entry.unchanged(index, self))) return last.visible
    const used: Entry[] = []
    const prepare = (row: Rows[number]): NamedRow => {
      if (row.kind !== "message") return row
      const { message, showReply } = row
      let entry = cached.get(message)
      if (!entry || entry.showReply !== showReply || !entry.unchanged(index, self)) {
        const { find, unchanged } = trackNicks(index, self)
        entry = { showReply, body: messageBody(message, showReply, find), unchanged }
        cached.set(message, entry)
      }
      used.push(entry)
      return { ...row, body: entry.body }
    }
    const visible = groups.map(([key, rows]): [number, NamedRow[]] => [key, rows.map(prepare)])
    last = { groups, visible, used }
    return visible
  }
}

export const ChunkView = memo(function ChunkView({ chunk, edge, previous, divider, statusMode, nicks, ...props }: Props) {
  const [prepare] = useState(prepareGroups)
  const groups = useMemo(() => {
    const rows = buildRows(chunk.messages, previous, divider, statusMode)
    const all = rowGroups(chunk.messages, rows)
    return edge === "older" ? all.slice(-1) : edge === "newer" ? all.slice(0, 1) : all
  }, [chunk.messages, previous, divider, statusMode, edge])
  return <ChunkRows {...props} edge={edge} visible={prepare(groups, nicks)} />
})

type RowProps = Pick<Props, "flash" | "noHover" | "now" | "unreadRef" | "onReply" | "onJump"> & {
  readonly edge: Props["edge"]
  readonly visible: NamedGroups
}

const ChunkRows = memo(function ChunkRows({ edge, flash, noHover, now, visible, unreadRef, onReply, onJump }: RowProps) {
  const render = (row: NamedRow) => {
    switch (row.kind) {
      case "day":
        return (
          <div key={row.key} className="day-break" data-row={row.key}>
            <span>{dayLabel(row.ts, now)}</span>
          </div>
        )
      case "unread":
        return (
          <div key={row.key} ref={unreadRef} className="unread-break" data-row={row.key} data-unread-line>
            <span>{row.text}</span>
          </div>
        )
      case "activity": {
        const { activity, message } = row
        if (activity.kind === "margin") {
          return (
            <div key={row.key} className="margin-row" data-row={row.key}>
              <MarginMarks text={activity.text} lines={activity.lines} />
            </div>
          )
        }
        if (activity.kind === "group") {
          return (
            <details key={row.key} className="row row-event status-fold" data-row={row.key}>
              <summary className="body">{activity.text}</summary>
              <ul>
                {activity.lines.map((line) => <li key={line.id}>{line.text}</li>)}
              </ul>
            </details>
          )
        }
        const timed = activity.kind === "event"
        return (
          <div key={row.key} className="row row-event" data-row={row.key} data-kind={timed ? message.kind : undefined}>
            {timed && <time dateTime={new Date(message.ts).toISOString()} title={fullTime(message.ts)}>{clockTime(message.ts)}</time>}
            <p className="body">{activity.text}</p>
          </div>
        )
      }
      case "message":
        return (
          <MessageRow
            key={row.key}
            message={row.message}
            lead={row.lead}
            noHover={noHover}
            showReply={row.showReply}
            flash={flash === row.message.id}
            body={row.body}
            onReply={onReply}
            onJump={onJump}
          />
        )
      default:
        return row satisfies never
    }
  }
  return (
    <div className="chunk" ref={noHover && !edge ? rememberHeight : undefined}>
      {visible.map(([key, rows]) => (
        <div key={key} className="row-group" ref={noHover ? rememberHeight : undefined}>
          {rows.map(render)}
        </div>
      ))}
    </div>
  )
})
