import { act, Profiler, StrictMode } from "react"
import { createRoot } from "react-dom/client"
import { expect, it, vi } from "vitest"

import { layout } from "@/core/presentation"
import { createTimeline, limits, reduce, type Timeline } from "@/core/timeline"
import type { Buffer, Message } from "@/protocol"
import { ChunkView } from "./ChunkView"
import { TimelineView } from "./TimelineView"

vi.mock("../kit/context", () => ({
  useSession: () => ({ follow: vi.fn(), near: vi.fn() }),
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

it("opens the latest page on touch before mounting the rest of the cached messages", () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  vi.stubGlobal("ResizeObserver", class {
    observe() {}
    disconnect() {}
  })
  const host = document.createElement("div")
  const root = createRoot(host)
  const message = (id: number): Message => ({ id, ts: id * 1000, buffer: 1, nick: "birch", kind: "message", text: "hello", self: false, highlight: false })
  const tail = Array.from({ length: limits.tail }, (_, i) => message(i + 2))
  const room: Buffer = { id: 1, network: 2, name: "birch", kind: "query", muted: false, closed: false, readUpTo: 1, newest: tail.length + 1, unread: tail.length, mentions: 0 }
  const reading: Timeline = {
    ...createTimeline(null, null), status: "ready", following: false, edge: { kind: "detached", floor: 1, tail, behind: true },
    chunks: [{ key: "first", messages: [message(1)] }],
  }
  const rendered: string[][] = []
  const sample = () => {
    rendered.push(Array.from(host.querySelectorAll("article.row"), row => row.getAttribute("data-row") ?? ""))
  }
  const show = (timeline: Timeline) => act(() => root.render(
    <Profiler id="history" onRender={sample}>
      <TimelineView noHover buffer={room} name={room.name} timeline={timeline} nick="me" nicks={() => []} onReply={vi.fn()} onEdit={vi.fn()} />
    </Profiler>,
  ))
  try {
    show(reading)
    rendered.length = 0
    show(reduce(reading, { type: "latest" }))
    const keys = tail.map(message => "m" + String(message.id))
    expect(rendered[0]).toEqual(keys.slice(-limits.page))
    expect(rendered.at(-1)).toEqual(keys)
  } finally {
    act(() => root.unmount())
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
