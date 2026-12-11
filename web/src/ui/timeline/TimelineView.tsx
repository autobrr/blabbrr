import { ArrowDown, ArrowUp } from "lucide-react"
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react"

import { layout } from "@/core/presentation"
import type { NickFinder } from "@/core/roster"
import type { Pending, Timeline } from "@/core/timeline"
import type { Buffer, Message, MessageId } from "@/protocol"

import { plural, useSession, useSessionState } from "../kit"
import { BeforeCommit } from "./BeforeCommit"
import { ChunkView } from "./ChunkView"
import { currentSpeed, edgeMargin, scrollSpeed, stillSpeed, type Speed } from "./edge"
import { scrollMemory, type Anchor } from "./memory"
import { PendingRow } from "./PendingRow"

type Props = {
  readonly buffer: Buffer
  readonly name: string
  readonly timeline: Timeline
  readonly nick: string
  readonly nicks: NickFinder
  readonly onReply: (message: Message) => void
  readonly onEdit: (pending: Pending) => void
}

const { followSlackPx } = layout
const flashMs = 1800
const targetOffsetRatio = 0.3

export function TimelineView({ buffer, name, timeline, nick, nicks, onReply, onEdit }: Props) {
  const session = useSession()
  const bufferId = buffer.id
  const scroller = useRef<HTMLDivElement>(null)
  const content = useRef<HTMLDivElement>(null)
  const anchor = useRef<Anchor | null>(timeline.following ? null : scrollMemory.anchor(bufferId))
  const speed = useRef<Speed>(stillSpeed)
  const heldJustBefore = useRef(false)
  const shownDetached = useRef(timeline.edge.kind === "detached")
  const [flash, setFlash] = useState<MessageId | null>(null)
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
    const target = timeline.target
    if (timeline.status === "ready" && target !== null && target.serial > scrollMemory.handled(bufferId)) {
      scrollMemory.handle(bufferId, target.serial)
      speed.current = stillSpeed
      if (target.row === "latest") {
        box.scrollTop = 0
      } else {
        const row = inner.querySelector<HTMLElement>(`[data-row="m${target.row}"]`)
        if (row !== null) {
          box.scrollTop += row.getBoundingClientRect().top - box.getBoundingClientRect().top - box.clientHeight * targetOffsetRatio
          setFlash(target.row)
        }
      }
      capture()
    }
  }, [timeline.target, timeline.status, bufferId, capture])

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
    if (flash === null) {
      return
    }
    const timer = setTimeout(() => setFlash(null), flashMs)
    return () => clearTimeout(timer)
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

  const { chunks, unseen } = timeline
  const empty = chunks.length === 0
  const replacing = timeline.status === "loading" && !empty
  const detached = timeline.edge.kind === "detached"
  const showLatestPill = timeline.status === "ready" && (!timeline.following || detached)
  const showUnreadPill = divider !== null && !unreadSeen && buffer.kind !== "server" && timeline.status === "ready"

  return (
    <div className="timeline">
      <div ref={scroller} className="scroller" onScroll={onScroll} tabIndex={0} role="log" aria-label={`Messages in ${name}`} aria-live="off">
        <div ref={content} className="content" data-settling={replacing ? "" : undefined}>
          {timeline.status === "loading" && empty && <Skeleton />}
          {timeline.status === "failed" && (
            <Edge tone="error" text="This conversation could not be loaded." action="Try again" onAction={() => session.retry(bufferId)} />
          )}
          {timeline.status === "ready" && empty && timeline.pending.length === 0 && <p className="timeline-empty">Nothing has been said here yet.</p>}
          {!empty && timeline.status !== "failed" && (
            <>
              {timeline.failed.older ? (
                <Edge tone="error" text="Earlier messages could not be loaded." action="Try again" onAction={() => session.retry(bufferId)} />
              ) : timeline.hasOlder ? (
                <Edge tone="busy" text="Loading earlier messages" />
              ) : (
                <Edge tone="quiet" text={`This is where ${name} begins.`} />
              )}
            </>
          )}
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
          {detached && !empty && timeline.status === "ready" && (
            timeline.failed.newer ? (
              <Edge tone="error" text="Newer messages could not be loaded." action="Try again" onAction={() => session.retry(bufferId)} />
            ) : (
              <Edge tone="busy" text="Loading newer messages" />
            )
          )}
          {timeline.pending.map((pending) => (
            <PendingRow key={pending.tag} pending={pending} nick={nick} onResend={resend} onEdit={onEdit} onDiscard={discard} />
          ))}
        </div>
      </div>
      {showUnreadPill && (
        <button type="button" className="pill pill-top" onClick={() => session.jump(bufferId, divider)}>
          <ArrowUp size={14} aria-hidden />
          Jump to where you left off
        </button>
      )}
      {showLatestPill && (
        <button type="button" className="pill pill-bottom" data-mentions={unseen.mentions > 0 ? "" : undefined} onClick={() => session.latest(bufferId)}>
          <ArrowDown size={14} aria-hidden />
          {unseen.mentions > 0
            ? plural(unseen.mentions, "new mention", "new mentions")
            : unseen.count > 0
              ? plural(unseen.count, "new message", "new messages")
              : "Jump to latest"}
        </button>
      )}
    </div>
  )
}

function Edge({ tone, text, action, onAction }: { tone: "busy" | "quiet" | "error"; text: string; action?: string; onAction?: () => void }) {
  return (
    <div className="edge" data-tone={tone} role={tone === "error" ? "alert" : undefined}>
      <span>{text}</span>
      {action !== undefined && (
        <button type="button" onClick={onAction}>
          {action}
        </button>
      )}
    </div>
  )
}

const skeletonWidths = [62, 38, 81, 45, 70, 28, 56, 74, 33, 60]

function Skeleton() {
  return (
    <div className="skeleton" aria-hidden>
      {skeletonWidths.map((width, index) => (
        <span key={index} style={{ inlineSize: `${width}%` }} />
      ))}
    </div>
  )
}
