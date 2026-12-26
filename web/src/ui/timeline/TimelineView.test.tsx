import { act, Profiler, StrictMode } from "react"
import { createRoot } from "react-dom/client"
import { expect, it, vi } from "vitest"

import { layout } from "@/core/presentation"
import { createTimeline, limits, reduce, type Timeline } from "@/core/timeline"
import type { Buffer, Message } from "@/protocol"
import type * as Context from "../kit"
import { ChunkView } from "./ChunkView"
import { TimelineView } from "./TimelineView"

const noNicks = { index: new Map<string, string>(), self: "" }
const session = vi.hoisted(() => ({ follow: vi.fn(), landed: vi.fn(), near: vi.fn(), pageOnce: vi.fn(), showMentions: vi.fn(), status: vi.fn(() => "grouped") }))
vi.mock("../kit", async (original) => ({
  ...await original<typeof Context>(),
  useSession: () => session,
  useSessionState: session.status,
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
        <TimelineView hasBanner={false} noHover={false} buffer={room} name={room.name} timeline={timeline} nick="me" nicks={noNicks} onReply={vi.fn()} onEdit={vi.fn()} />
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

const message = (id: number): Message => ({ id, ts: id * 1000, buffer: 1, nick: "birch", kind: "message", text: "hello", self: false, highlight: false })

function renderPhone(room: Buffer) {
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
  const rendered: string[][] = []
  const reports: number[] = []
  const rows = host.getElementsByTagName("article")
  const report = () => { reports.push(rows.length) }
  const controls = { nicks: noNicks, onReply: vi.fn(), onEdit: vi.fn() }
  session.near.mockImplementation(report)
  session.pageOnce.mockReset()
  session.follow.mockImplementation(report)
  const sample = () => {
    rendered.push(Array.from(rows, row => row.dataset.row ?? ""))
    resize?.()
  }
  const show = (timeline: Timeline) => {
    act(() => root.render(
      <Profiler id="history" onRender={sample}>
        <TimelineView hasBanner={false} noHover buffer={room} name={room.name} timeline={timeline} nick="me" {...controls} />
      </Profiler>,
    ))
    expect(resize).toBeDefined()
  }
  const cleanup = () => {
    act(() => root.unmount())
    session.follow.mockReset()
    session.near.mockReset()
    vi.unstubAllGlobals()
  }
  return { host, rendered, reports, show, cleanup }
}

it.each([
  [limits.chunks, "PageDown", ".scroller"],
  [12, "PageDown", ".scroller"],
  [limits.chunks, "PageDown", "article button"],
  [limits.chunks, " ", ".scroller"],
] as const)("keeps the reader's place when the browser snaps back after loading a page (%i chunks, %j on %s)", (size, key, selector) => {
  const room: Buffer = { id: 217, network: 2, name: "#help", kind: "channel", muted: false, closed: false, readUpTo: 120, newest: 120, unread: 0, mentions: 0 }
  const chunks = Array.from({ length: size + 1 }, (_, i) => ({ key: String(i), messages: [message(100 + i)] }))
  const reading: Timeline = { ...createTimeline(null, null), status: "ready", following: false, hasOlder: true, chunks: chunks.slice(0, -1) }
  const { host, show, cleanup } = renderPhone(room)
  try {
    show(reading)
    const box = host.querySelector<HTMLElement>(".scroller")!
    let position = -900
    const expanded = () => box.querySelector(`[data-row=m${String(100 + size)}]`) !== null
    Object.defineProperties(box, {
      scrollTop: { get: () => position, set: (value: number) => { position = value } },
      clientHeight: { value: 874 },
      scrollHeight: { get: () => expanded() ? 5545 : 3058 },
    })
    for (const [index, chunk] of box.querySelectorAll(".chunk").entries()) {
      const bounds = () => new DOMRect(0, (expanded() ? -3250 : -715) - position + (index - 1) * 32, 400, 32)
      chunk.getBoundingClientRect = bounds
      for (const child of chunk.querySelectorAll(".row-group, article")) child.getBoundingClientRect = bounds
    }
    const scroll = (top: number) => {
      position = top
      box.dispatchEvent(new Event("scroll"))
    }
    const press = (input: string) => host.querySelector(selector)!.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, key: input }))

    scroll(-900)
    press(key)
    scroll(-715)
    if (size === limits.chunks) expect(session.pageOnce.mock.calls).toEqual([[room.id, "newer"]])
    show({ ...reading, chunks: size === limits.chunks ? chunks.slice(1) : chunks })
    expect(position).toBe(-3250)
    scroll(-3000)
    const row = box.querySelector<HTMLElement>("[data-row=m109]")!
    const offset = row.getBoundingClientRect().top
    expect(offset).toBe(6)
    session.pageOnce.mockClear()
    session.near.mockClear()
    press(key)
    scroll(-4670)
    expect(session.pageOnce).not.toHaveBeenCalled()
    expect(session.near).not.toHaveBeenCalledWith(room.id, "older", true)
    expect(row.getBoundingClientRect().top).toBe(offset)

    press("PageUp")
    scroll(-4670)
    expect(position).toBe(-4670)
    if (size === limits.chunks) expect(session.pageOnce.mock.calls).toEqual([[room.id, "older"]])
    scroll(-500)
    expect(position).toBe(-4670)
    box.dispatchEvent(new WheelEvent("wheel", { bubbles: true, deltaY: 100 }))
    scroll(-500)
    expect(position).toBe(-500)

    press("PageDown")
    scroll(0)
    press("PageDown")
    vi.spyOn(performance, "now").mockReturnValue(performance.now() + 1000)
    scroll(-900)
    expect(position).toBe(-900)
  } finally {
    vi.restoreAllMocks()
    cleanup()
  }
})

it("only requests a page on vertical input when hidden events fill the window", () => {
  const room: Buffer = { id: 1, network: 2, name: "#help", kind: "channel", muted: false, closed: false, readUpTo: 900, newest: 1000, unread: 0, mentions: 0 }
  const chunks = Array.from({ length: limits.chunks * 8 }, (_, i) => ({
    key: String(i),
    messages: [{ ...message(i + 100), kind: "join" as const, text: "" }],
  }))
  const state: Timeline = { ...createTimeline(null, null), status: "ready", hasOlder: true, chunks, following: false }
  session.status.mockReturnValue("hidden")
  const { host, show, cleanup } = renderPhone(room)
  try {
    show(state)
    const box = host.querySelector<HTMLElement>(".scroller")!
    const wheel = (extra: WheelEventInit) => box.dispatchEvent(new WheelEvent("wheel", { bubbles: true, deltaY: 40, ...extra }))
    const touch = (type: string, ...points: number[][]) => {
      const touches = points.map(([clientX, clientY]) => ({ clientX, clientY }))
      box.dispatchEvent(Object.assign(new Event(type, { bubbles: true }), { touches }))
    }
    wheel({ deltaX: 100 })
    wheel({ ctrlKey: true })
    wheel({ shiftKey: true })
    box.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, key: "PageDown", ctrlKey: true }))
    box.querySelector("span")!.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, key: "PageUp" }))
    touch("touchstart", [150, 100])
    touch("touchmove", [250, 140])
    touch("touchstart", [150, 100], [150, 120])
    touch("touchmove", [150, 40])
    expect(session.pageOnce).not.toHaveBeenCalled()
    wheel({ deltaY: -90 })
    box.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, key: "PageDown" }))
    touch("touchstart", [150, 100])
    touch("touchmove", [150, 145])
    touch("touchmove", [150, 150])
    expect(session.pageOnce.mock.calls).toEqual([[room.id, "older"], [room.id, "newer"], [room.id, "older"]])
  } finally {
    cleanup()
    session.status.mockReturnValue("grouped")
  }
})

it("waits for the unread marker beyond a chunk of hidden joins", () => {
  session.status.mockReturnValue("hidden")
  vi.stubGlobal("IntersectionObserver", class {
    observe() {}
    disconnect() {}
  })
  const room: Buffer = { id: 1, network: 2, name: "#help", kind: "channel", muted: false, closed: false, readUpTo: 1, newest: 4, unread: 1, mentions: 0 }
  const join = (id: number): Message => ({ ...message(id), kind: "join", text: "" })
  const reading: Timeline = {
    ...createTimeline(null, 1), status: "ready", following: false, target: { row: 1, unread: true },
    chunks: [{ key: "first", messages: [message(1), join(2)] }],
  }
  const { host, show, cleanup } = renderPhone(room)
  try {
    show(reading)
    expect(host.querySelector("[data-unread-line]")).toBeNull()
    show({ ...reading, chunks: [...reading.chunks, { key: "second", messages: [join(3)] }, { key: "third", messages: [message(4)] }] })
    expect(host.querySelector("[data-unread-line]")?.getAttribute("data-row")).toBe("unread-4")
    expect(host.querySelector("[data-flash]")?.getAttribute("data-row")).toBe("m1")
  } finally {
    cleanup()
    session.status.mockReset()
  }
})

it.each(["older", "newer"] as const)("shows the nearest %s chunk first while keeping the reader's row", (edge) => {
  const room: Buffer = { id: 1, network: 2, name: "birch", kind: "query", muted: false, closed: false, readUpTo: 5, newest: 5, unread: 0, mentions: 0 }
  const chunks = [1, 2, 3, 4, 5].map((id) => ({ key: "m" + String(id), messages: [message(id)] }))
  const reading: Timeline = { ...createTimeline(null, null), status: "ready", following: false, chunks: chunks.slice(2, 3) }
  const { host, rendered, reports, show, cleanup } = renderPhone(room)
  try {
    show(reading)
    const before = host.querySelector("article.row")
    rendered.length = 0
    reports.length = 0
    session.near.mockClear()
    const expanded = { ...reading, chunks: edge === "older" ? chunks.slice(0, 3) : chunks.slice(2) }
    show(expanded)
    expect(rendered[0]).toEqual(edge === "older" ? ["m2", "m3"] : ["m3", "m4"])
    expect(rendered.at(-1)).toEqual(edge === "older" ? ["m1", "m2", "m3"] : ["m3", "m4", "m5"])
    expect(host.querySelector("[data-row=m3]")).toBe(before)
    expect(new Set(reports)).toEqual(new Set([2, 3]))
    const requests = session.near.mock.calls.filter(([, side]) => side === edge)
    expect(requests[0]).toEqual([room.id, edge, false])
    expect(requests.at(-1)).toEqual([room.id, edge, true])

    show(reading)
    rendered.length = 0
    const row = edge === "older" ? 1 : 5
    show({ ...expanded, target: { row } })
    expect(rendered[0]).toContain("m" + String(row))
    expect(host.querySelector("[data-flash]")?.getAttribute("data-row")).toBe("m" + String(row))
  } finally {
    cleanup()
  }
})

it.each(["older", "newer"] as const)("paints the nearest rows of a full %s page before the rest", (edge) => {
  const head = limits.chunk * 3
  const room: Buffer = { id: 1, network: 2, name: "birch", kind: "query", muted: false, closed: false, readUpTo: head, newest: head, unread: 0, mentions: 0 }
  const chunks = [1, limits.chunk + 1, 2 * limits.chunk + 1].map((start) => ({
    key: "m" + String(start),
    messages: Array.from({ length: limits.chunk }, (_, i) => message(start + i)),
  }))
  const initial = edge === "older" ? chunks.slice(-1) : chunks.slice(0, 1)
  const reading: Timeline = { ...createTimeline(null, null), status: "ready", following: false, chunks: initial }
  const { rendered, show, cleanup } = renderPhone(room)
  try {
    show(reading)
    rendered.length = 0
    show({ ...reading, chunks })
    const ids = chunks.flatMap(chunk => chunk.messages.map(({ id }) => "m" + String(id)))
    const immediate = rendered[0] ?? []
    expect(immediate.length).toBeGreaterThan(limits.chunk)
    expect(immediate.length).toBeLessThan(2 * limits.chunk)
    expect(immediate).toEqual(edge === "older" ? ids.slice(-immediate.length) : ids.slice(0, immediate.length))
    expect(rendered.at(-1)).toEqual(ids)
  } finally {
    cleanup()
  }
})

it.each([
  [limits.tail, 0, limits.chunk],
  [limits.page + 1, 0, limits.chunk + 1],
  [limits.page + limits.instantTail, 0, limits.instantTail],
  [190, 10, 40],
  [188, 12, 88],
  [limits.page, limits.page, limits.chunk],
] as const)("first shows enough visible rows for an instant jump from %i messages and %i grouped joins", (size, joins, firstPage) => {
  const tail = Array.from({ length: size + joins }, (_, i): Message =>
    i < size ? message(i + 2) : { ...message(i + 2), kind: "join", text: "" })
  const room: Buffer = { id: 1, network: 2, name: "birch", kind: "query", muted: false, closed: false, readUpTo: 1, newest: tail.length + 1, unread: tail.length, mentions: 0 }
  const reading: Timeline = {
    ...createTimeline(null, null), status: "ready", following: false, edge: { kind: "detached", floor: 1, tail, behind: true },
    chunks: [{ key: "first", messages: [message(1)] }],
  }
  const { host, rendered, reports, show, cleanup } = renderPhone(room)
  try {
    show(reading)
    rendered.length = 0
    reports.length = 0
    const scroller = host.querySelector<HTMLElement>(".scroller")
    if (!scroller) throw new Error("Missing transcript")
    scroller.scrollTop = -500
    const measure = vi.spyOn(scroller, "getBoundingClientRect")
    const live = reduce(reading, { type: "latest" })
    show(live)
    expect(scroller.scrollTop).toBe(0)
    expect(measure).not.toHaveBeenCalled()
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
    cleanup()
  }
})

it("keeps the unread line with its message and the reply button focused when joins disappear", () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  const host = document.createElement("div")
  document.body.append(host)
  const root = createRoot(host)
  const messages = Array.from({ length: limits.chunk }, (_, i): Message =>
    i === 1 ? { ...message(2), kind: "join", text: "" } : message(i + 1))
  const props = {
    chunk: { key: "first", messages }, previous: null, divider: 10, flash: null, noHover: true,
    now: 100_000, nicks: noNicks, onReply: vi.fn(), onJump: vi.fn(),
  }
  try {
    act(() => root.render(<ChunkView {...props} statusMode="grouped" />))
    const row = host.querySelector("[data-row=m11]")!
    expect(row.previousElementSibling?.hasAttribute("data-unread-line")).toBe(true)
    const reply = row.querySelector("button")!
    act(() => reply.focus())
    expect(document.activeElement).toBe(reply)
    act(() => root.render(<ChunkView {...props} statusMode="hidden" />))
    expect(host.querySelector("[data-row=m11]")).toBe(row)
    expect(row.previousElementSibling?.hasAttribute("data-unread-line")).toBe(true)
    expect(document.activeElement).toBe(reply)
    expect(row.parentElement?.querySelectorAll(".row")).toHaveLength(10)
  } finally {
    act(() => root.unmount())
    host.remove()
    vi.unstubAllGlobals()
  }
})

it("builds desktop actions only for messages the reader visits", () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  const host = document.createElement("div")
  document.body.append(host)
  const root = createRoot(host)
  const messages: Message[] = Array.from({ length: 100 }, (_, i) => ({
    id: i + 1, ts: i * 1000, buffer: 1, nick: "birch", kind: "message", text: "hello", self: false, highlight: false,
  }))
  const props = {
    chunk: { key: "first", messages }, previous: null, divider: null, flash: null,
    now: 100_000, statusMode: "grouped" as const, nicks: noNicks, onReply: vi.fn(), onJump: vi.fn(),
  }
  try {
    act(() => root.render(<ChunkView {...props} noHover={false} />))
    const rows = host.querySelectorAll("article.row")
    expect(rows).toHaveLength(messages.length)
    expect(host.querySelectorAll(".row-actions button")).toHaveLength(0)
    act(() => { rows[0]?.dispatchEvent(new MouseEvent("pointerover", { bubbles: true })) })
    expect(rows[0]?.querySelectorAll(".row-actions button")).toHaveLength(3)
    expect(host.querySelectorAll(".row-actions button")).toHaveLength(3)
    const followup = rows[1]!
    expect(followup.hasAttribute("data-lead")).toBe(false)
    act(() => { followup.dispatchEvent(new FocusEvent("focusin", { bubbles: true })) })
    expect(followup.querySelectorAll(".row-actions button")).toHaveLength(3)
    const reply = (row: Element) => row.querySelector<HTMLButtonElement>("button[aria-label='Reply to birch']")!
    act(() => reply(followup).focus())
    act(() => root.render(<ChunkView {...props} noHover />))
    expect(document.activeElement).toBe(reply(followup))
    expect(host.querySelectorAll(".row-actions")).toHaveLength(messages.length)
    expect(host.querySelectorAll(".row-actions button[aria-label='Reply to birch']")).toHaveLength(messages.length)
    expect(host.querySelectorAll(".row-actions .copy")).toHaveLength(0)
    const next = rows[2]!
    act(() => reply(next).focus())
    act(() => root.render(<ChunkView {...props} noHover={false} />))
    expect(document.activeElement).toBe(reply(next))
    expect(next.querySelectorAll(".row-actions button")).toHaveLength(3)
    expect(host.querySelectorAll(".row-actions")).toHaveLength(3)
  } finally {
    act(() => root.unmount())
    host.remove()
    vi.unstubAllGlobals()
  }
})

it("only reads message text again when a name in it gains or loses highlighting", () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  const host = document.createElement("div")
  const root = createRoot(host)
  const reads = new Set<number>()
  const messages = Array.from({ length: 800 }, (_, i) => ({
    ...message(i + 1),
    get text() { reads.add(i); return i === 703 ? "ask [willow] here" : "hello there" },
  }))
  const props = {
    chunk: { key: "first", messages }, previous: null, divider: null, flash: null, noHover: false,
    now: 100_000, statusMode: "grouped" as const, onReply: vi.fn(), onJump: vi.fn(),
  }
  const show = (people: string[], self = "me") => {
    reads.clear()
    const index = new Map(people.map((name) => [name.toLowerCase(), name]))
    act(() => root.render(<ChunkView {...props} nicks={{ index, self }} />))
    return host.querySelector(".nick-ref")
  }
  try {
    expect(show([])).toBeNull()
    expect(reads.size).toBe(800)
    expect(show(["oak"])).toBeNull()
    expect(reads.size).toBe(0)
    const hit = show(["willow"])
    expect(hit?.textContent).toBe("willow")
    expect([...reads]).toEqual([703])
    expect(show(["oak", "willow"])).toBe(hit)
    expect(reads.size).toBe(0)
    expect(show(["willow"], "Willow")?.hasAttribute("data-self")).toBe(true)
    expect([...reads]).toEqual([703])
    expect(show([])).toBeNull()
    expect([...reads]).toEqual([703])
  } finally {
    act(() => root.unmount())
    vi.unstubAllGlobals()
  }
})

it("keeps a tall mention on screen while messages arrive", () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  vi.stubGlobal("ResizeObserver", class { observe() {}; disconnect() {} })
  let waiting: (() => void)[] = []
  vi.stubGlobal("IntersectionObserver", class {
    constructor(callback: (entries: unknown[]) => void, { rootMargin }: IntersectionObserverInit) {
      const rows: Element[] = []
      this.observe = row => { rows.push(row) }
      waiting.push(() => callback(rows.map(target => ({ target, isIntersecting: true, intersectionRatio: rootMargin ? 0 : 0.2 }))))
    }
    observe: (row: Element) => void
    disconnect() {}
  })
  const host = document.createElement("div")
  const root = createRoot(host)
  const room: Buffer = { id: 1, network: 2, name: "#lounge", kind: "channel", muted: false, closed: false, readUpTo: 0, newest: 2, unread: 2, mentions: 1 }
  const lines = [{ ...message(1), highlight: true }, message(2)]
  const show = (messages: Message[]) => {
    act(() => root.render(
      <TimelineView hasBanner={false} noHover={false} buffer={room} name={room.name} nick="me" timeline={{ ...createTimeline(null, null), status: "ready", chunks: [{ key: "a", messages }] }} nicks={noNicks} onReply={vi.fn()} onEdit={vi.fn()} />,
    ))
    const observers = waiting
    waiting = []
    for (const deliver of observers) deliver()
  }
  try {
    show(lines)
    show([...lines, message(3)])
    expect(session.showMentions.mock.calls).toEqual([[1, [1]], [1, [1]]])
  } finally {
    act(() => root.unmount())
    session.showMentions.mockReset()
    vi.unstubAllGlobals()
  }
})

it("keeps the unread observer and scroll report stable through unrelated renders", () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true)
  const observe = vi.fn()
  const disconnect = vi.fn()
  vi.stubGlobal("IntersectionObserver", class { observe = observe; disconnect = disconnect })
  vi.stubGlobal("ResizeObserver", class { observe() {}; disconnect() {} })
  const host = document.createElement("div")
  const root = createRoot(host)
  const room: Buffer = { id: 1, network: 2, name: "#lounge", kind: "channel", muted: false, closed: false, readUpTo: 1, newest: 2, unread: 1, mentions: 0 }
  const timeline: Timeline = { ...createTimeline(null, 1), status: "ready", chunks: [{ key: "a", messages: [message(1), message(2)] }] }
  const show = (next: Timeline) => act(() => root.render(
    <TimelineView hasBanner={false} noHover={false} buffer={{ ...room }} name={room.name} nick="me" timeline={next} nicks={noNicks} onReply={vi.fn()} onEdit={vi.fn()} />,
  ))
  try {
    show(timeline)
    expect(observe).toHaveBeenCalledWith(host.querySelector("[data-unread-line]"))
    session.near.mockClear()
    for (let i = 0; i < 12; i++) show(timeline)
    expect(session.near).not.toHaveBeenCalled()
    expect(observe).toHaveBeenCalledTimes(1)
    expect(disconnect).not.toHaveBeenCalled()
    show({ ...timeline, divider: null })
    expect(disconnect).toHaveBeenCalledTimes(1)
  } finally {
    act(() => root.unmount())
    vi.unstubAllGlobals()
  }
})
