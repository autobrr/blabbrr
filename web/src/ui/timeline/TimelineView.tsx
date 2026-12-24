import { ArrowDown, ArrowUp } from "lucide-react"
import { use, useCallback, useDeferredValue, useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef, useState } from "react"

import { buildRows, historyPanel, landingRow, layout, scheduleFlashEnd, timelineJumps, type HistoryEdge } from "@/core/presentation"
import type { TranscriptNames } from "@/core/roster"
import { limits, rowBlocks, wouldTrim, type Pending, type RowBlock, type Target, type Timeline } from "@/core/timeline"
import type { Buffer, Message, MessageId, StatusMode } from "@/protocol"

import { ActionMenuArea, messageMenu, NickActions, showFailure, useSession, useSessionState } from "../kit"
import { relayActions } from "./relay"
import { BeforeCommit } from "./BeforeCommit"
import { ChunkView } from "./ChunkView"
import { MarginBar } from "./MarginBar"
import { ScrollBar } from "./ScrollBar"
import { currentSpeed, edgeMargin, pageToward, quietGapMs, scrollSpeed, stillSpeed, type Direction, type Speed } from "./edge"
import { scrollMemory, type Anchor } from "./memory"
import { PendingRow } from "./PendingRow"
import { copySelection } from "./selection"

type Props = {
  readonly noHover: boolean
  readonly hasBanner: boolean
  readonly buffer: Buffer
  readonly name: string
  readonly timeline: Timeline
  readonly nick: string
  readonly nicks: TranscriptNames
  readonly onReply: (message: Message) => void
  readonly onEdit: (pending: Pending) => void
}

const { followSlackPx, targetOffsetRatio } = layout

function newestRows(blocks: RowBlock[], mode: StatusMode) {
  let count = 0
  const first = blocks.findLastIndex(({ chunk, before, divider }) => {
    for (const row of buildRows(chunk.messages, before, divider, mode)) {
      if ("message" in row) count++
    }
    return count >= limits.instantTail
  })
  return first > 0 ? blocks.slice(first) : blocks
}

type PageBlock = RowBlock & { readonly edge?: "older" | "newer" }

function nearestRows(blocks: RowBlock[], start?: string, end?: string): PageBlock[] {
  const first = blocks.findIndex(block => block.chunk.key === start)
  const older = blocks[first - 1]
  if (first > 1 && older) return [{ ...older, edge: "older" }, ...blocks.slice(first)]
  const last = blocks.findLastIndex(block => block.chunk.key === end)
  const newer = blocks[last + 1]
  if (last >= 0 && last < blocks.length - 2 && newer) return [...blocks.slice(0, last + 1), { ...newer, edge: "newer" }]
  return blocks
}

function firstBelow(rows: HTMLCollection, top: number): Element | undefined {
  let low = 0
  let high = rows.length
  while (low < high) {
    const middle = (low + high) >> 1
    const row = rows[middle]
    if (row && row.getBoundingClientRect().bottom > top) high = middle
    else low = middle + 1
  }
  return rows[low]
}

function firstVisible(content: HTMLElement, top: number) {
  for (let block = firstBelow(content.children, top); block; block = block.nextElementSibling ?? undefined) {
    if (block.hasAttribute("data-row")) return block
    if (!block.classList.contains("chunk")) continue
    const group = firstBelow(block.children, top)
    if (!group) continue
    const row = firstBelow(group.children, top)
    const anchor = row?.hasAttribute("data-unread-line") ? row.nextElementSibling : row
    if (anchor) return anchor
  }
}

export function TimelineView({ noHover, hasBanner, buffer, name, timeline, nick, nicks, onReply, onEdit }: Props) {
  const session = useSession()
  const bufferId = buffer.id
  const scroller = useRef<HTMLDivElement>(null)
  const content = useRef<HTMLDivElement>(null)
  const anchor = useRef<Anchor | null>(null)
  const speed = useRef<Speed>(stillSpeed)
  const measured = useRef(0)
  const keyScroll = useRef<{ direction: Direction; at: number } | null>(null)
  const touch = useRef<{ x: number; y: number } | null>(null)
  const heldJustBefore = useRef(false)
  const shownDetached = useRef(timeline.edge.kind === "detached")
  const [landing, setLanding] = useState<{ target: Target; id: MessageId } | null>(null)
  const activeLanding = landing?.target === timeline.target ? landing : null
  const flash = activeLanding?.id ?? null
  const [seenDivider, setSeenDivider] = useState<MessageId | null>(null)
  const [now] = useState(() => Date.now())
  const statusMode = useSessionState((state) => state.preferences.statusMessages)
  const blocks = rowBlocks(timeline, statusMode)
  const { chunks, load, target } = timeline
  const start = chunks[0]?.key
  const end = chunks.at(-1)?.key
  const page = useMemo(() => noHover ? { start, end, load, target } : null, [noHover, start, end, load, target])
  const ready = useDeferredValue(page)
  let shown: PageBlock[] = blocks
  if (page && ready && ready !== page && timeline.status === "ready") {
    if (ready.load !== load && timeline.edge.kind === "attached" && target?.row === "latest" && timeline.following) {
      shown = newestRows(blocks, statusMode)
    } else if (ready.load === load && target === ready.target && !timeline.following) {
      shown = nearestRows(blocks, ready.start, ready.end)
    }
  }
  const partial = shown !== blocks
  const openingLatest = partial && timeline.following
  const shape = useMemo(() => ({ timeline, statusMode, partial, hasBanner }), [timeline, statusMode, partial, hasBanner])

  const capture = useCallback(() => {
    const box = scroller.current
    const inner = content.current
    if (box === null || inner === null) {
      return
    }
    if (openingLatest || (-box.scrollTop < 2 && !shownDetached.current)) {
      anchor.current = null
      return
    }
    const top = box.getBoundingClientRect().top
    const first = firstVisible(inner, top + 1)
    const key = first?.getAttribute("data-row") ?? undefined
    anchor.current =
      first === undefined || key === undefined ? null : { key, offset: first.getBoundingClientRect().top - top, scrollTop: box.scrollTop }
  }, [openingLatest])

  const restore = useCallback(() => {
    const justBefore = heldJustBefore.current
    heldJustBefore.current = false
    const box = scroller.current
    const held = anchor.current
    if (box === null || held === null) {
      return
    }
    const find = (key: string) => content.current?.querySelector<HTMLElement>(`[data-row="${CSS.escape(key)}"]`)
    let row = find(held.key)
    if (!row && held.key.startsWith("s")) {
      const group = landingRow(timeline, statusMode, Number(held.key.slice(1)))
      if (group) row = find(group.key)
    }
    if (row === null || row === undefined) {
      capture()
      return
    }
    const movedFrom = justBefore ? held.scrollTop : box.scrollTop
    const offset = justBefore ? held.offset : held.offset + held.scrollTop - box.scrollTop
    const drift = row.getBoundingClientRect().top - box.getBoundingClientRect().top - offset
    if (Math.abs(drift) >= 0.5) {
      box.scrollTop += drift
      measured.current = box.scrollTop
    }
    speed.current = { ...speed.current, scrollTop: speed.current.scrollTop + box.scrollTop - movedFrom }
    anchor.current = { key: row.dataset.row ?? held.key, offset, scrollTop: box.scrollTop }
  }, [capture, timeline, statusMode])

  const holdBeforeChange = useCallback(() => {
    capture()
    heldJustBefore.current = true
  }, [capture])

  const tight = wouldTrim(timeline)
  const leavingLatest = tight && !timeline.following && timeline.inflight.older
  const report = useCallback((direction?: Direction) => {
    const box = scroller.current
    if (box === null || openingLatest) {
      return
    }
    const fromBottom = -box.scrollTop
    measured.current = box.scrollTop
    const fromTop = box.scrollHeight - box.clientHeight - fromBottom
    const towardOlder = currentSpeed(speed.current, performance.now())
    const step = tight && !partial && pageToward(box.clientHeight, fromTop, fromBottom, towardOlder, direction)
    const follow = !tight || (!shownDetached.current && !leavingLatest && step !== "older")
    session.follow(bufferId, fromBottom < followSlackPx && follow)
    const prefetch = !partial && !tight
    session.near(bufferId, "older", prefetch && fromTop < edgeMargin(box.clientHeight, Math.max(towardOlder, 0)))
    session.near(bufferId, "newer", prefetch && fromBottom < edgeMargin(box.clientHeight, Math.max(-towardOlder, 0)))
    if (step) session.pageOnce(bufferId, step)
  }, [session, bufferId, openingLatest, partial, tight, leavingLatest])

  const onScroll = useCallback(() => {
    const box = scroller.current
    if (!box) return
    const held = anchor.current
    const delta = measured.current - box.scrollTop
    const direction = delta >= 1 ? "older" : delta <= -1 ? "newer" : undefined
    const now = performance.now()
    const key = keyScroll.current
    if (key && now - key.at >= quietGapMs) {
      keyScroll.current = null
    } else if (key && direction && direction !== key.direction) {
      box.scrollTop = measured.current
      return
    } else if (key && direction) {
      key.at = now
    }
    if (held === null || Math.abs(held.scrollTop - box.scrollTop) >= 1) {
      capture()
    }
    speed.current = scrollSpeed(speed.current, now, box.scrollTop)
    report(direction)
  }, [capture, report])

  const endKeyScroll = () => { keyScroll.current = null }

  const nudge = (dy: number) => {
    const box = scroller.current
    if (!box || !tight || dy === 0) return
    const remaining = dy < 0 ? box.scrollHeight - box.clientHeight + box.scrollTop : -box.scrollTop
    if (remaining <= 1) report(dy < 0 ? "older" : "newer")
  }

  const recall = useEffectEvent(() => {
    if (!timeline.following) anchor.current ??= scrollMemory.anchor(bufferId)
    restore()
  })

  useLayoutEffect(() => {
    recall()
    return () => {
      const held = anchor.current
      scrollMemory.remember(bufferId, held === null ? null : { ...held, scrollTop: 0 })
    }
  }, [bufferId])

  useLayoutEffect(() => {
    const box = scroller.current
    const inner = content.current
    if (box === null || inner === null) {
      return
    }
    if (partial && timeline.target?.row !== "latest") return
    const next = scrollMemory.takeTarget(timeline, statusMode)
    if (next !== null) {
      const { target, hit } = next
      speed.current = stillSpeed
      if (hit === null) {
        box.scrollTop = 0
      } else {
        const row = inner.querySelector<HTMLElement>(`[data-row="${hit.key}"]`)
        if (row) {
          const day = target.unread && row.previousElementSibling?.matches(".day-break") ? row.previousElementSibling : null
          const start = day ?? row
          const margin = target.unread ? parseFloat(getComputedStyle(start).marginTop) : 0
          box.scrollTop += start.getBoundingClientRect().top - margin - box.getBoundingClientRect().top - box.clientHeight * targetOffsetRatio
          setLanding({ target, id: hit.flash })
        }
      }
      capture()
    }
    if (timeline.status === "ready" && target) session.landed(bufferId, target)
  }, [timeline, statusMode, capture, partial, target, session, bufferId])

  useLayoutEffect(() => {
    shownDetached.current = timeline.edge.kind === "detached"
    report()
  }, [timeline, statusMode, report])

  const onResize = useEffectEvent(() => {
    restore()
    report()
  })

  useEffect(() => {
    const box = scroller.current
    const inner = content.current
    if (box === null || inner === null) {
      return
    }
    const observer = new ResizeObserver(onResize)
    observer.observe(box)
    observer.observe(inner)
    return () => observer.disconnect()
  }, [])

  useEffect(() => {
    if (flash !== null) return scheduleFlashEnd(() => setLanding(null))
  }, [flash])

  const divider = timeline.divider
  const unreadSeen = divider !== null && seenDivider === divider
  const observeUnread = useCallback((line: HTMLDivElement | null) => {
    if (!line || divider === null || unreadSeen) return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) setSeenDivider(divider)
      },
      { root: line.closest(".scroller") },
    )
    observer.observe(line)
    return () => observer.disconnect()
  }, [divider, unreadSeen])

  const mentioned = buffer.mentions > 0
  useEffect(() => {
    const box = scroller.current
    if (!mentioned || !box) return
    const rows = box.querySelectorAll("article[data-highlight]")
    if (!rows.length) {
      session.showMentions(bufferId, [])
      return
    }
    const whole = new Set<MessageId>()
    const across = new Set<MessageId>()
    const answered = new Set<Set<MessageId>>()
    const watch = (shown: Set<MessageId>, options: IntersectionObserverInit) => {
      const observer = new IntersectionObserver((entries) => {
        for (const { target: row, isIntersecting, intersectionRatio } of entries) {
          const id = Number(row.getAttribute("data-row")?.slice(1))
          if (isIntersecting && intersectionRatio >= Number(options.threshold)) shown.add(id)
          else shown.delete(id)
        }
        answered.add(shown)
        if (answered.size === 2) session.showMentions(bufferId, Array.from(new Set([...whole, ...across])).sort((a, b) => a - b))
      }, { root: box, ...options })
      for (const row of rows) observer.observe(row)
      return observer
    }
    const observers = [watch(whole, { threshold: 0.99 }), watch(across, { rootMargin: "-50% 0px", threshold: 0 })]
    return () => { for (const observer of observers) observer.disconnect() }
  }, [session, bufferId, mentioned, shape])

  const jump = useCallback((id: MessageId) => session.jump(bufferId, id), [session, bufferId])
  const resend = useCallback((tag: string) => session.resend(bufferId, tag), [session, bufferId])
  const discard = useCallback((tag: string) => session.discard(bufferId, tag), [session, bufferId])

  const { before, after, settling } = historyPanel(timeline, name)
  const retry = (direction: Direction) => {
    session.retry(bufferId)
    if (tight) session.pageOnce(bufferId, direction)
  }
  const { unread, latest } = timelineJumps(timeline, buffer.kind)

  const forNick = use(NickActions)
  const actionsFor = (target: Element) => {
    const author = target.closest(".row[data-lead] > .nick")
    if (!author && (!noHover || target.closest("a, button") || !target.closest(".text, time"))) return []
    const row = target.closest<HTMLElement>("article.row[data-row^='m']")
    const id = Number(row?.dataset.row?.slice(1))
    if (!id) return []
    for (const { chunk } of shown) {
      const message = chunk.messages.find((m) => m.id === id)
      if (!message) continue
      if (!author) return messageMenu(session, message, true)
      const relay = relayActions(message, (source, enabled) => {
        session.setRelay(bufferId, source, enabled).catch((error: unknown) => showFailure(error, `blabbrr could not change how it reads ${source}.`))
      })
      return !message.self && !message.via && message.kind !== "action" ? [...forNick(message.nick), ...relay] : relay
    }
    return []
  }
  return (
    <ActionMenuArea className="timeline" actionsFor={actionsFor}>
      <div
        ref={scroller}
        className="scroller"
        onScroll={onScroll}
        onScrollEnd={endKeyScroll}
        onPointerDown={endKeyScroll}
        onBlur={endKeyScroll}
        onWheel={event => {
          endKeyScroll()
          if (!event.ctrlKey && !event.shiftKey && !event.metaKey && Math.abs(event.deltaY) > Math.abs(event.deltaX)) nudge(event.deltaY)
        }}
        onKeyDown={event => {
          endKeyScroll()
          if (event.defaultPrevented || event.ctrlKey || event.metaKey || event.altKey || event.nativeEvent.isComposing) return
          const direct = event.target === event.currentTarget
          const dy = direct && event.key === " " ? (event.shiftKey ? -1 : 1)
            : ["PageUp", "Home", "ArrowUp"].includes(event.key) ? -1
            : ["PageDown", "End", "ArrowDown"].includes(event.key) ? 1 : 0
          if (!dy) return
          keyScroll.current = { direction: dy < 0 ? "older" : "newer", at: performance.now() }
          if (direct) nudge(dy)
        }}
        onTouchStart={event => {
          const point = event.touches[0]
          touch.current = point && event.touches.length === 1 ? { x: point.clientX, y: point.clientY } : null
        }}
        onTouchMove={event => {
          const point = event.touches[0]
          const start = touch.current
          if (!point || event.touches.length !== 1) {
            touch.current = null
            return
          }
          if (!start) return
          const dy = start.y - point.clientY
          if (Math.abs(dy) < 32 || Math.abs(dy) <= Math.abs(start.x - point.clientX)) return
          touch.current = { x: point.clientX, y: point.clientY }
          nudge(dy)
        }}
        tabIndex={0}
        role="log"
        aria-label={`Messages in ${name}`}
        aria-live="off"
      >
        <div ref={content} className="content" data-margin={statusMode === "margin" ? "" : undefined} onCopy={copySelection} data-settling={settling ? "" : undefined}>
          <Edge edge={before} retry={() => retry("older")} />
          <BeforeCommit watch={shape} onBeforeChange={holdBeforeChange} onChanged={restore}>
            {shown.map(({ chunk, before, divider, edge }) => (
              <ChunkView
                key={chunk.key}
                chunk={chunk}
                edge={edge}
                noHover={noHover}
                previous={before}
                divider={divider}
                flash={flash !== null && chunk.messages.some((message) => message.id === flash) ? flash : null}
                now={now}
                statusMode={statusMode}
                nicks={nicks}
                unreadRef={divider === null ? undefined : observeUnread}
                onReply={onReply}
                onJump={jump}
              />
            ))}
          </BeforeCommit>
          <Edge edge={after} retry={() => retry("newer")} />
          {timeline.pending.map((pending) => (
            <PendingRow key={pending.tag} pending={pending} nick={nick} onResend={resend} onEdit={onEdit} onDiscard={discard} />
          ))}
          {statusMode === "margin" && (
            <>
              <ScrollBar scroller={scroller} />
              <MarginBar blocks={shown} scroller={scroller} />
            </>
          )}
        </div>
      </div>
      {unread !== null && !unreadSeen && (
        <button type="button" className="pill pill-top" onClick={() => session.jump(bufferId, unread.id, true)}>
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
    </ActionMenuArea>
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
