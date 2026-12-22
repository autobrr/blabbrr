import { afterEach, describe, expect, it, vi } from "vitest"

import { createPingEditor, pingPanel } from "./pings"

const empty = { count: 0, scanned: 30, hits: [] }
const saved = (words: readonly string[]) => Promise.resolve(words)
const preview = () => Promise.resolve(empty)

function pending<T>() {
  let finish: (result: T) => void = () => { throw new Error("No pending call") }
  const promise = new Promise<T>((resolve) => { finish = resolve })
  return { promise, finish }
}

afterEach(() => { vi.useRealTimers() })

describe("the mention editor", () => {
  it("cannot replace the stored list while loading or after a failed read", async () => {
    const save = vi.fn(saved)
    const editor = createPingEditor({ read: () => Promise.reject(new Error("offline")), save, preview })
    editor.dispatch({ kind: "refresh" })
    editor.dispatch({ kind: "enter" })
    editor.dispatch({ kind: "paste", text: "rain,sun" })
    await Promise.resolve()
    editor.dispatch({ kind: "paste", text: "snow,wind" })
    expect(save).not.toHaveBeenCalled()
    expect(editor.get().problem).toContain("did not load")
  })

  it("keeps the latest words through close and reopen while saves are queued", async () => {
    const first = pending<readonly string[]>()
    const read = vi.fn(() => saved(["rain"]))
    const save = vi.fn(saved).mockImplementationOnce(() => first.promise)
    const editor = createPingEditor({ read, save, preview })
    editor.dispatch({ kind: "refresh" })
    editor.dispatch({ kind: "enter" })
    await Promise.resolve()
    editor.dispatch({ kind: "type", text: "snow," })
    editor.dispatch({ kind: "paste", text: "sun;wind" })
    editor.dispatch({ kind: "remove", text: "snow" })
    editor.dispatch({ kind: "leave" })
    editor.dispatch({ kind: "refresh" })
    editor.dispatch({ kind: "enter" })
    first.finish(["rain", "snow"])
    await Promise.resolve()
    await Promise.resolve()
    expect(read).toHaveBeenCalledTimes(1)
    expect(editor.get().words).toEqual(["rain", "sun", "wind"])
    expect(editor.get().removed).toBeNull()
    expect(save.mock.calls).toEqual([[["rain", "snow"]], [["rain", "sun", "wind"]]])
  })

  it("reports only the latest refused save when a notification closes the editor", async () => {
    const first = Promise.withResolvers<never>()
    const last = Promise.withResolvers<never>()
    const save = vi.fn().mockReturnValueOnce(first.promise).mockReturnValueOnce(last.promise)
    const earlier = vi.fn()
    const current = vi.fn()
    const formFailure = vi.fn().mockReturnValueOnce(earlier).mockReturnValueOnce(current)
    const editor = createPingEditor({ read: () => saved([]), save, preview, formFailure })
    editor.dispatch({ kind: "refresh" })
    editor.dispatch({ kind: "enter" })
    await Promise.resolve()
    editor.dispatch({ kind: "type", text: "snow," })
    editor.dispatch({ kind: "type", text: "rain," })
    editor.dispatch({ kind: "leave" })
    first.reject(new Error("superseded"))
    await Promise.resolve()
    expect(earlier).not.toHaveBeenCalled()
    expect(current).not.toHaveBeenCalled()
    const refusal = new Error("not saved")
    last.reject(refusal)
    await Promise.resolve()
    expect(current).toHaveBeenCalledExactlyOnceWith(refusal)
    expect(earlier).not.toHaveBeenCalled()
  })

  it("restores the server list and explains a refused save", async () => {
    const editor = createPingEditor({
      read: () => saved(["snow"]), save: () => Promise.reject(new Error("offline")), preview,
    })
    editor.dispatch({ kind: "refresh" })
    editor.dispatch({ kind: "enter" })
    await Promise.resolve()
    editor.dispatch({ kind: "remove", text: "snow" })
    await Promise.resolve()
    await Promise.resolve()
    expect(editor.get()).toMatchObject({ ready: true, words: ["snow"], removed: null, problem: "Not saved: offline" })
  })

  it("debounces typing and ignores previews after another edit or closing", async () => {
    vi.useFakeTimers()
    const first = pending<typeof empty>()
    const last = pending<typeof empty>()
    const lookup = vi.fn(preview).mockImplementationOnce(() => first.promise).mockImplementationOnce(() => last.promise)
    const editor = createPingEditor({ read: () => saved([]), save: saved, preview: lookup })
    editor.dispatch({ kind: "refresh" })
    editor.dispatch({ kind: "enter" })
    await Promise.resolve()
    editor.dispatch({ kind: "type", text: "ra" })
    editor.dispatch({ kind: "type", text: "rain" })
    await vi.advanceTimersByTimeAsync(299)
    expect(lookup).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(lookup).toHaveBeenCalledWith(["rain"])
    editor.dispatch({ kind: "type", text: "snow" })
    await vi.advanceTimersByTimeAsync(300)
    first.finish(empty)
    await Promise.resolve()
    expect(editor.get().loading).toBe(true)
    editor.dispatch({ kind: "leave" })
    last.finish(empty)
    await Promise.resolve()
    expect(editor.get()).toMatchObject({ draft: "", summary: null, loading: false })
  })

  it("keeps a matching preview and drops it when a failed save forces a reload", async () => {
    const lookup = vi.fn(preview)
    const read = vi.fn(() => Promise.reject<readonly string[]>(new Error("offline"))).mockImplementationOnce(() => saved(["snow"]))
    const editor = createPingEditor({ read, save: () => Promise.reject(new Error("offline")), preview: lookup })
    editor.dispatch({ kind: "refresh" })
    editor.dispatch({ kind: "enter" })
    await Promise.resolve()
    await Promise.resolve()
    editor.dispatch({ kind: "type", text: "s" })
    expect(lookup).toHaveBeenCalledTimes(1)
    expect(editor.get().summary).toContain("your words")
    editor.dispatch({ kind: "type", text: "sun," })
    await Promise.resolve()
    await Promise.resolve()
    expect(editor.get()).toMatchObject({ ready: false, summary: null, loading: false, hits: [] })
  })
})

it("leaves out example messages from a conversation this client does not show, and the total that counts them", () => {
  const room = { id: 1, network: 1, name: "#chat", kind: "channel", muted: false, closed: false, readUpTo: 0, newest: 0, unread: 0, mentions: 0 } as const
  const hit = (id: number, buffer: number) => ({
    message: { id, buffer, ts: 1, kind: "message" as const, nick: "ivy", text: "sun", self: false, highlight: false }, before: "", match: "sun", after: "",
  })
  const state = { ready: true, words: ["sun"], draft: "", removed: null, problem: null, summary: "In the last 9 messages, your words would have pinged you 2 times.", hits: [hit(1, 1), hit(2, 8)], loading: false }
  expect(pingPanel(state, [], [room])).toMatchObject({ summary: null, hits: [{ id: 1 }] })
  expect(pingPanel(state, [], [room, { ...room, id: 8 }])).toMatchObject({ summary: state.summary, hits: [{ id: 1 }, { id: 2 }] })
})
