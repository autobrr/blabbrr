import { act, Profiler, StrictMode } from "react"
import { createRoot } from "react-dom/client"
import { expect, it, vi } from "vitest"

import { layout } from "@/core/presentation"
import { createTimeline, limits, reduce, type Timeline } from "@/core/timeline"
import type { Buffer, Message } from "@/protocol"
import { ChunkView } from "./ChunkView"
import { TimelineView } from "./TimelineView"

const session = vi.hoisted(() => ({ follow: vi.fn(), near: vi.fn() }))
vi.mock("../kit/context", () => ({
  useSession: () => session,
  useSessionState: () => "grouped",
}))

it("expires a jump into a cached conversation when React replays mount effects", () => {
  vi.useFakeTimers()
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  vi.stubGlobal("ResizeObserver", class {
    observe() {}
    disconnect() {}
  })
  const host = document.createElement("div")
  const root = createRoot(host)
  const line: Message = { id: 7, ts: 1000, buffer: 1, nick: "birch", kind: "message", text: "hello", self: false, highlight: false }
  const room: Buffer = { id: 1, network: 2, name: "birch", kind: "query", muted: false, closed: false, readUpTo: 7, newest: 7, unread: 0, mentions: 0 }
  const timeline: Timeline = {
    ...createTimeline(null, null), status: "ready", target: { row: 7 }, edge: { kind: "attached" },
    chunks: [{ key: "first", messages: [line] }],
  }
  try {
    act(() => root.render(
      <StrictMode>
        <TimelineView noHover={false} buffer={room} name={room.name} timeline={timeline} nick="me" nicks={() => []} onReply={vi.fn()} onEdit={vi.fn()} />
      </StrictMode>,
    ))
    expect(host.querySelector("[data-flash]")?.getAttribute("data-row")).toBe("m7")
    act(() => { vi.advanceTimersByTime(layout.flashMs) })
    expect(host.querySelectorAll("[data-flash]").length).toBe(0)
  } finally {
    act(() => root.unmount())
    vi.useRealTimers()
    vi.unstubAllGlobals()
  }
})

it.each([
  [limits.tail, 0, limits.page],
  [limits.page + 1, 0, limits.page + 1],
  [limits.page, limits.page, limits.page],
] as const)("opens a complete page on touch from %i messages and %i grouped joins", (size, joins, firstPage) => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  let resize: (() => void) | undefined
  vi.stubGlobal("ResizeObserver", class {
    readonly callback: () => void
    constructor(callback: () => void) { this.callback = callback }
    observe(target: Element) {
      if (target.classList.contains("scroller")) resize = this.callback
    }
    disconnect() {
      if (resize === this.callback) resize = undefined
    }
  })
  const host = document.createElement("div")
  const root = createRoot(host)
  const message = (id: number): Message => ({ id, ts: id * 1000, buffer: 1, nick: "birch", kind: "message", text: "hello", self: false, highlight: false })
  const tail = Array.from({ length: size + joins }, (_, i): Message =>
    i < size ? message(i + 2) : { ...message(i + 2), kind: "join", text: "" })
  const room: Buffer = { id: 1, network: 2, name: "birch", kind: "query", muted: false, closed: false, readUpTo: 1, newest: tail.length + 1, unread: tail.length, mentions: 0 }
  const reading: Timeline = {
    ...createTimeline(null, null), status: "ready", following: false, edge: { kind: "detached", floor: 1, tail, behind: true },
    chunks: [{ key: "first", messages: [message(1)] }],
  }
  const rendered: string[][] = []
  const reports: number[] = []
  const report = () => { reports.push(host.querySelectorAll("article.row").length) }
  session.near.mockImplementation(report)
  session.follow.mockImplementation(report)
  const sample = () => {
    rendered.push(Array.from(host.querySelectorAll("article.row"), row => row.getAttribute("data-row") ?? ""))
    resize?.()
  }
  const show = (timeline: Timeline) => act(() => root.render(
    <Profiler id="history" onRender={sample}>
      <TimelineView noHover buffer={room} name={room.name} timeline={timeline} nick="me" nicks={() => []} onReply={vi.fn()} onEdit={vi.fn()} />
    </Profiler>,
  ))
  try {
    show(reading)
    expect(resize).toBeDefined()
    rendered.length = 0
    reports.length = 0
    const live = reduce(reading, { type: "latest" })
    show(live)
    const keys = tail.slice(0, size).map(message => "m" + String(message.id))
    expect(rendered[0]).toEqual(keys.slice(-firstPage))
    expect(rendered.at(-1)).toEqual(keys)
    expect(new Set(reports)).toEqual(new Set([size]))

    const detached = reduce(reduce(live, { type: "follow", following: false }), { type: "gap", head: room.newest + 1 })
    show(detached)
    const first = host.querySelector("article.row")
    const loading = reduce(detached, { type: "latest" })
    expect(loading.status).toBe("loading")
    show(loading)
    expect(host.querySelector("article.row")).toBe(first)
    show(reduce(loading, { type: "pageFailed", fetch: { slot: "window", load: loading.load, cursor: { latest: true } } }))
    expect(host.querySelector("article.row")).toBe(first)
  } finally {
    act(() => root.unmount())
    session.follow.mockReset()
    session.near.mockReset()
    vi.unstubAllGlobals()
  }
})

it("builds desktop actions only for messages the reader visits", () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  const host = document.createElement("div")
  const root = createRoot(host)
  const messages: Message[] = Array.from({ length: 100 }, (_, i) => ({
    id: i + 1, ts: i * 1000, buffer: 1, nick: "birch", kind: "message", text: "hello", self: false, highlight: false,
  }))
  const props = {
    chunk: { key: "first", messages }, previous: null, divider: null, flash: null,
    now: 100_000, statusMode: "grouped" as const, nicks: () => [], onReply: vi.fn(), onJump: vi.fn(),
  }
  try {
    act(() => root.render(<ChunkView {...props} noHover={false} />))
    const rows = host.querySelectorAll("article.row")
    expect(rows).toHaveLength(messages.length)
    expect(host.querySelectorAll(".row-actions button")).toHaveLength(0)
    act(() => { rows[0]?.dispatchEvent(new MouseEvent("pointerover", { bubbles: true })) })
    expect(rows[0]?.querySelectorAll(".row-actions button")).toHaveLength(2)
    expect(host.querySelectorAll(".row-actions button")).toHaveLength(2)
    act(() => { rows[1]?.dispatchEvent(new FocusEvent("focusin", { bubbles: true })) })
    expect(rows[1]?.querySelectorAll(".row-actions button")).toHaveLength(2)
    act(() => root.render(<ChunkView {...props} noHover />))
    expect(host.querySelectorAll(".row-actions")).toHaveLength(messages.length)
    expect(host.querySelectorAll(".row-actions button[aria-label='Reply to birch']")).toHaveLength(messages.length)
    expect(host.querySelectorAll(".row-actions .copy")).toHaveLength(0)
    act(() => { rows[2]?.dispatchEvent(new FocusEvent("focusin", { bubbles: true })) })
    act(() => root.render(<ChunkView {...props} noHover={false} />))
    expect(rows[2]?.querySelectorAll(".row-actions button")).toHaveLength(2)
    expect(host.querySelectorAll(".row-actions")).toHaveLength(3)
  } finally {
    act(() => root.unmount())
    vi.unstubAllGlobals()
  }
})
