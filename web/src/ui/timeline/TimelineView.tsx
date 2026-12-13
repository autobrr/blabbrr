import { ArrowDown, ArrowUp } from "lucide-react"
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react"

import { historyPanel, layout, scheduleFlashEnd, timelineJumps, type HistoryEdge } from "@/core/presentation"
import type { NickFinder } from "@/core/roster"
import type { Pending, Target, Timeline } from "@/core/timeline"
import type { Buffer, Message, MessageId } from "@/protocol"

import { useSession, useSessionState } from "../kit"
import { BeforeCommit } from "./BeforeCommit"
import { ChunkView } from "./ChunkView"
import { currentSpeed, edgeMargin, scrollSpeed, stillSpeed, type Speed } from "./edge"
import { scrollMemory, type Anchor } from "./memory"
import { PendingRow } from "./PendingRow"
import { copySelection } from "./selection"

type Props = {
  readonly buffer: Buffer
  readonly name: string
  readonly timeline: Timeline
  readonly nick: string
  readonly nicks: NickFinder
  readonly onReply: (message: Message) => void
  readonly onEdit: (pending: Pending) => void
}

const { followSlackPx, targetOffsetRatio } = layout

export function TimelineView({ buffer, name, timeline, nick, nicks, onReply, onEdit }: Props) {
  const session = useSession()
  const bufferId = buffer.id
  const scroller = useRef<HTMLDivElement>(null)
  const content = useRef<HTMLDivElement>(null)
  const anchor = useRef<Anchor | null>(timeline.following ? null : scrollMemory.anchor(bufferId))
  const speed = useRef<Speed>(stillSpeed)
  const heldJustBefore = useRef(false)
  const shownDetached = useRef(timeline.edge.kind === "detached")
  const [landing, setLanding] = useState<Target | null>(null)
  const activeLanding = landing === timeline.target ? landing : null
  const flash = typeof activeLanding?.row === "number" ? activeLanding.row : null
  const [seenDivider, setSeenDivider] = useState<MessageId | null>(null)
  const [now] = useState(() => Date.now())
  const statusMode = useSessionState((state) => state.preferences.statusMessages)
  const shape = useMemo(() => ({ timeline, statusMode }), [timeline, statusMode])

  const capture = useCallback(() => {
    const box = scroller.current
    const inner = content.current
    if (box === null || inner === null) {
      return
    }
    if (-box.scrollTop < 2 && !shownDetached.current) {
      anchor.current = null
      return
    }
    const rows = inner.querySelectorAll<HTMLElement>("[data-row]")
    const top = box.getBoundingClientRect().top
    let low = 0
    let high = rows.length - 1
    let first: HTMLElement | undefined
    while (low <= high) {
      const middle = (low + high) >> 1
      const row = rows[middle]
      if (row !== undefined && row.getBoundingClientRect().bottom > top + 1) {
        first = row
        high = middle - 1
      } else {
        low = middle + 1
      }
    }
    const key = first?.dataset.row
    anchor.current =
      first === undefined || key === undefined ? null : { key, offset: first.getBoundingClientRect().top - top, scrollTop: box.scrollTop }
  }, [])

  const restore = useCallback(() => {
    const justBefore = heldJustBefore.current
    heldJustBefore.current = false
    const box = scroller.current
    const held = anchor.current
    if (box === null || held === null) {
      return
    }
    const row = content.current?.querySelector<HTMLElement>(`[data-row="${CSS.escape(held.key)}"]`)
    if (row === null || row === undefined) {
      capture()
      return
    }
    const movedFrom = justBefore ? held.scrollTop : box.scrollTop
    const offset = justBefore ? held.offset : held.offset + held.scrollTop - box.scrollTop
    const drift = row.getBoundingClientRect().top - box.getBoundingClientRect().top - offset
    if (Math.abs(drift) >= 0.5) {
      box.scrollTop += drift
    }
    speed.current = { ...speed.current, scrollTop: speed.current.scrollTop + box.scrollTop - movedFrom }
    anchor.current = { key: held.key, offset, scrollTop: box.scrollTop }
  }, [capture])

  const holdBeforeChange = useCallback(() => {
    capture()
    heldJustBefore.current = true
  }, [capture])

  const report = useCallback(() => {
    const box = scroller.current
    if (box === null) {
      return
    }
    const fromBottom = -box.scrollTop
    const fromTop = box.scrollHeight - box.clientHeight - fromBottom
    const towardOlder = currentSpeed(speed.current, performance.now())
    session.follow(bufferId, fromBottom < followSlackPx)
    session.near(bufferId, "older", fromTop < edgeMargin(box.clientHeight, Math.max(towardOlder, 0)))
    session.near(bufferId, "newer", fromBottom < edgeMargin(box.clientHeight, Math.max(-towardOlder, 0)))
  }, [session, bufferId])

  const onScroll = useCallback(() => {
    const box = scroller.current
    const held = anchor.current
    if (box === null || held === null || Math.abs(box.scrollTop - held.scrollTop) >= 1) {
      capture()
    }
    if (box !== null) {
      speed.current = scrollSpeed(speed.current, performance.now(), box.scrollTop)
    }
    report()
  }, [capture, report])

  useLayoutEffect(() => {
    const box = scroller.current
    const inner = content.current
    if (box === null || inner === null) {
      return
    }
    const target = scrollMemory.takeTarget(timeline.status, timeline.target)
    if (target !== null) {
      speed.current = stillSpeed
      if (target.row === "latest") {
        box.scrollTop = 0
      } else {
        const row = inner.querySelector<HTMLElement>(`[data-row="m${target.row}"]`)
        if (row !== null) {
          box.scrollTop += row.getBoundingClientRect().top - box.getBoundingClientRect().top - box.clientHeight * targetOffsetRatio
          setLanding(target)
        }
      }
      capture()
    }
  }, [timeline.target, timeline.status, capture])

  useLayoutEffect(() => {
    shownDetached.current = timeline.edge.kind === "detached"
  })

  useLayoutEffect(() => {
    restore()
    report()
  })

  useEffect(() => {
    const box = scroller.current
    const inner = content.current
    if (box === null || inner === null) {
      return
    }
    const observer = new ResizeObserver(() => {
      restore()
      report()
    })
    observer.observe(box)
    observer.observe(inner)
    return () => observer.disconnect()
  }, [restore, report])

  useEffect(
    () => () => {
      const held = anchor.current
      scrollMemory.remember(bufferId, held === null ? null : { ...held, scrollTop: 0 })
    },
    [bufferId],
  )

  useEffect(() => {
    if (flash !== null) return scheduleFlashEnd(() => setLanding(null))
  }, [flash])

  const divider = timeline.divider
  const unreadSeen = divider !== null && seenDivider === divider
  useEffect(() => {
    const box = scroller.current
    const line = content.current?.querySelector("[data-unread-line]")
    if (box === null || line === null || line === undefined) {
      return
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setSeenDivider(divider)
        }
      },
      { root: box },
    )
    observer.observe(line)
    return () => observer.disconnect()
  })

  const jump = useCallback((id: MessageId) => session.jump(bufferId, id), [session, bufferId])
  const resend = useCallback((tag: string) => session.resend(bufferId, tag), [session, bufferId])
  const discard = useCallback((tag: string) => session.discard(bufferId, tag), [session, bufferId])

  const { chunks } = timeline
  const { before, after, settling } = historyPanel(timeline, name)
  const retry = () => session.retry(bufferId)
  const { unread, latest } = timelineJumps(timeline, buffer.kind)

  return (
    <div className="timeline">
      <div ref={scroller} className="scroller" onScroll={onScroll} tabIndex={0} role="log" aria-label={`Messages in ${name}`} aria-live="off">
        <div ref={content} className="content" onCopy={copySelection} data-settling={settling ? "" : undefined}>
          <Edge edge={before} retry={retry} />
          <BeforeCommit watch={shape} onBeforeChange={holdBeforeChange} onChanged={restore}>
            {chunks.map((chunk, index) => (
              <ChunkView
                key={chunk.key}
                chunk={chunk}
                previous={chunks[index - 1]?.messages.at(-1) ?? null}
                divider={divider}
                flash={flash !== null && chunk.messages.some((message) => message.id === flash) ? flash : null}
                now={now}
                statusMode={statusMode}
                nicks={nicks}
                onReply={onReply}
                onJump={jump}
              />
            ))}
          </BeforeCommit>
          <Edge edge={after} retry={retry} />
          {timeline.pending.map((pending) => (
            <PendingRow key={pending.tag} pending={pending} nick={nick} onResend={resend} onEdit={onEdit} onDiscard={discard} />
          ))}
        </div>
      </div>
      {unread !== null && !unreadSeen && (
        <button type="button" className="pill pill-top" onClick={() => jump(unread.id)}>
          <ArrowUp size={14} aria-hidden />
          {unread.text}
        </button>
      )}
      {latest !== null && (
        <button type="button" className="pill pill-bottom" data-mentions={latest.mentions ? "" : undefined} onClick={() => session.latest(bufferId)}>
          <ArrowDown size={14} aria-hidden />
          {latest.text}
        </button>
      )}
    </div>
  )
}

function Edge({ edge, retry }: { edge: HistoryEdge | null; retry: () => void }) {
  if (edge === null) return null
  if (edge.kind === "skeleton") {
    return (
      <div className="skeleton" aria-hidden>
        {edge.widths.map((width, index) => (
          <span key={index} style={{ inlineSize: `${width}%` }} />
        ))}
      </div>
    )
  }
  if (edge.kind === "empty") return <p className="timeline-empty">{edge.text}</p>
  return (
    <div className="edge" data-tone={edge.kind} role={edge.kind === "error" ? "alert" : undefined}>
      <span>{edge.text}</span>
      {edge.kind === "error" && <button type="button" onClick={retry}>{edge.action}</button>}
    </div>
  )
}
