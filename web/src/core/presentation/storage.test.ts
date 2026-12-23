import { describe, expect, it, vi } from "vitest"

import type { CleanupCommand, CleanupPreview, CleanupRequest, CleanupStatus, LoggingChange, RetentionChange, RetentionPreview, StorageReport } from "@/protocol"

import { createStorageEditor, storagePanel } from "./storage"
import { trackerWording } from "./wording"

const forever = { days: 0, count: 0, includeEarlier: false }
const year = { ...forever, days: 365 }

function fixture(): StorageReport {
  return {
    revision: 1, logging: { revision: 3, all: {}, networks: {}, rooms: {} }, default: forever, expired: 0, lastCheck: 0, paused: false, fileBytes: 4096,
    databaseBytes: 4096, walBytes: 8192, reusableBytes: 0,
    networks: [{ id: 1, name: "First", rule: year }, { id: 2, name: "Second", rule: null }],
    rooms: Array.from({ length: 400 }, (_, index) => ({
      id: index + 10, network: index === 1 ? 2 : 1, name: index < 2 ? "#feed" : `#room${index}`, kind: index === 2 ? "query" : "channel",
      detectedBy: index === 0 ? "Fixture" : "", type: "auto", rule: null, effective: index === 1 ? forever : year,
      source: index === 1 ? "default" : "network", closed: index === 3,
    })),
  }
}

const impact: RetentionPreview = {
  confirmation: "one-time", revision: 1,
  rooms: [{ buffer: 10, effective: year, expiring: 41, protected: 2, payloadBytes: 1536, oldest: 10 }],
}

async function start(data = fixture()) {
  const read = vi.fn(() => Promise.resolve(data))
  const confirm = vi.fn(() => Promise.resolve(data))
  const preview = vi.fn((_: RetentionChange) => Promise.resolve(impact))
  const setType = vi.fn(() => Promise.resolve(data))
  const saveLogging = vi.fn((_: LoggingChange) => Promise.resolve(data))
  const previewCleanup = vi.fn((_: CleanupRequest): Promise<CleanupPreview> => Promise.resolve({ confirmation: "single-use", total: 17, byKind: { join: { removing: 17, protected: 6 } } }))
  const cleanupStatus = vi.fn((): Promise<CleanupStatus> => Promise.resolve({ id: "review", state: "done", removed: 17, total: 17 }))
  const confirmCleanup = vi.fn((command: CleanupCommand): Promise<CleanupStatus> => Promise.resolve({
    id: "review", state: "stop" in command ? "stopping" : "running", total: 17, removed: 0,
  }))
  const editor = createStorageEditor({ read, confirm, preview, setType, saveLogging,
    previewCleanup, confirmCleanup, cleanupStatus, formFailure: () => () => {} })
  editor.dispatch({ kind: "enter" })
  await Promise.resolve()
  const panel = () => storagePanel(editor.get(), trackerWording)
  return { data, panel, dispatch: editor.dispatch, confirm, preview, setType, read, saveLogging, previewCleanup, confirmCleanup, cleanupStatus }
}

describe("history settings shared by web and Rune", () => {
  it("distinguishes inherited rules from overrides when reviewing Keep forever", async () => {
    const { dispatch, panel, preview } = await start()
    preview.mockResolvedValue({ ...impact, rooms: [] })
    for (const text of ["default", "network-1", "room-10"]) {
      dispatch({ kind: "select", text })
      dispatch({ kind: "mode", text: "forever" })
      dispatch({ kind: "review" })
      await Promise.resolve()
      const warning = panel().review?.warning
      if (text === "room-10") expect(warning).toContain("This setting stops automatic expiry.")
      else expect(warning).toContain("only for conversations that inherit this rule. Overrides stay active")
      dispatch({ kind: "back" })
    }
  })

  it("shows recent growth and a time estimate only when the server has enough samples", async () => {
    const data = fixture()
    const limits = { storage: 0, uploads: 0, reserve: 0 }
    const growth = { hours: 24, bytes: 3145728, remainingHours: 19 }
    const capacity = { limits, files: 4096, database: 4194304, free: 2097152, pending: 0, growth }
    const { panel } = await start({ ...data, capacity, pendingWalPages: 23 })
    expect(panel().usage).toContain("23 pages waiting for checkpoint")
    expect(panel().usage).toContain("3.0 MiB added in 24 hours")
    expect(panel().usage).toContain("about 19 hours until uploads pause at this rate")
    expect((await start()).panel().usage).not.toContain("at this rate")
  })

  it("explains how to restore file sharing when the uploads folder cannot open", async () => {
    const { panel } = await start({ ...fixture(), pressure: "unavailable" })
    expect(panel().warning).toContain("Check the uploads folder and restart blabbrr.")
  })

  it("distinguishes a live feed interruption from a failed history write", async () => {
    const ingestion = { failures: 0, interruptions: 2, queued: 3, longestWriteMs: 150, longestWaitMs: 58 }
    const before = await start({ ...fixture(), ingestion })
    expect(before.panel().warning).toContain("autobrr disconnected unexpectedly 2 times")
    expect(before.panel().warning).not.toContain("could not save")
    expect(before.panel().usage).toContain("3 operations queued")
    expect(before.panel().usage).toContain("longest history write 150 ms")
    const after = await start({ ...fixture(), ingestion: { ...ingestion, failures: 1, interruptions: 0 }, pressure: "full" })
    expect(after.panel().warning).toContain("Uploads paused")
    expect(after.panel().warning).toContain("could not save 1 incoming message")
    expect(after.panel().warning).not.toContain("autobrr")
    expect((await start()).panel().warning).toBeNull()
  })

  it("keeps the warning general when file counts or disk space are unknown", async () => {
    const { panel } = await start({ ...fixture(), pressure: "unknown" })
    expect(panel().warning).toBe("Cannot check storage usage. Uploads are paused.")
  })

  it("shows free space and upload pressure without changing the saved rule", async () => {
    const data = fixture()
    const limits = { storage: 20480, uploads: 8192, reserve: 1048576 }
    const capacity = { limits, files: 8192, database: 12288, free: 2097152, pending: 0 }
    const { panel, confirm, preview } = await start({ ...data, capacity, pressure: "full" })
    expect(panel().usage).toContain("8.0 KiB of 8.0 KiB uploads")
    expect(panel().usage).toContain("20.0 KiB of 20.0 KiB server budget")
    expect(panel().usage).toContain("2.0 MiB free on disk")
    expect(panel().warning).toContain("Uploads paused")
    expect(panel().draft.mode).toBe("forever")
    expect(preview).not.toHaveBeenCalled()
    expect(confirm).not.toHaveBeenCalled()
  })

  it("finds the exact conversation in 400 rooms and keeps channel type separate from retention", async () => {
    const { dispatch, panel, preview, confirm, setType } = await start()
    dispatch({ kind: "choose" })
    expect(panel().picker?.choices).toHaveLength(8)
    dispatch({ kind: "search", text: "#feed" })
    expect(panel().picker?.choices.map(item => item.label)).toEqual(["#feed · First", "#feed · Second"])
    dispatch({ kind: "select", text: "room-10" })
    expect(panel().scope?.current).toContain("365 days")
    expect(panel().scope?.channel?.auto).toContain("Fixture")
    dispatch({ kind: "mode", text: "limited" })
    dispatch({ kind: "days", text: "30" })
    dispatch({ kind: "type", text: "chat" })
    await Promise.resolve()
    expect(setType).toHaveBeenCalledWith(10, "chat")
    expect(panel().draft.days).toBe("30")
    expect(preview).not.toHaveBeenCalled()
    expect(confirm).not.toHaveBeenCalled()
    dispatch({ kind: "select", text: "room-12" })
    expect(panel().scope?.channel).toBeNull()
    dispatch({ kind: "type", text: "announce" })
    expect(setType).toHaveBeenCalledTimes(1)
  })

  it("shows protected messages and requires an explicit confirmation before applying the reviewed rule", async () => {
    const { dispatch, panel, preview, confirm } = await start()
    dispatch({ kind: "select", text: "room-10" })
    dispatch({ kind: "mode", text: "limited" })
    dispatch({ kind: "days", text: "30" })
    dispatch({ kind: "count", text: "5000" })
    dispatch({ kind: "earlier" })
    dispatch({ kind: "review" })
    await Promise.resolve()
    expect(preview).toHaveBeenCalledWith({ buffer: 10, rule: { days: 30, count: 5000, includeEarlier: true } })
    expect(panel().review?.policy).toBe("#feed · First · 30 days or 5000 messages, whichever comes first · Includes imports and pre-upgrade history.")
    expect(panel().review?.summary).toBe("41 messages would expire in 1 conversation.")
    expect(panel().review?.detail).toContain("2 protected")
    expect(panel().review?.examples).toEqual(["#feed · First · 41"])
    dispatch({ kind: "back" })
    dispatch({ kind: "confirm" })
    expect(confirm).not.toHaveBeenCalled()
    dispatch({ kind: "review" })
    await Promise.resolve()
    dispatch({ kind: "confirm" })
    dispatch({ kind: "confirm" })
    await Promise.resolve()
    expect(confirm).toHaveBeenCalledExactlyOnceWith("one-time")
    expect(panel().review).toBeNull()
  })

  it("distinguishes a permanent override from inheriting and rejects invalid limits", async () => {
    const { dispatch, panel, preview } = await start()
    dispatch({ kind: "select", text: "room-10" })
    dispatch({ kind: "mode", text: "limited" })
    for (const text of ["", "0", "1.5", "-6", "36501"]) {
      dispatch({ kind: "days", text })
      dispatch({ kind: "review" })
      expect(panel().problem).toBeTruthy()
    }
    expect(preview).not.toHaveBeenCalled()
    dispatch({ kind: "mode", text: "forever" })
    dispatch({ kind: "review" })
    await Promise.resolve()
    expect(preview).toHaveBeenLastCalledWith({ buffer: 10, rule: forever })
    dispatch({ kind: "back" })
    dispatch({ kind: "mode", text: "inherit" })
    dispatch({ kind: "review" })
    expect(preview).toHaveBeenLastCalledWith({ buffer: 10, rule: null })
  })

  it("refreshes stale inheritance before offering a confirmation", async () => {
    const { dispatch, panel, preview, confirm, read } = await start()
    preview.mockResolvedValueOnce({ ...impact, revision: 3 })
    dispatch({ kind: "select", text: "room-10" })
    dispatch({ kind: "review" })
    await Promise.resolve()
    await Promise.resolve()
    expect(read).toHaveBeenCalledTimes(2)
    expect(panel().problem).toContain("changed on another device")
    expect(panel().review).toBeNull()
    dispatch({ kind: "confirm" })
    expect(confirm).not.toHaveBeenCalled()
  })

  it("drops a late preview after leaving and asks for a fresh one if the server rejects confirmation", async () => {
    const { dispatch, panel, preview, confirm } = await start()
    const late = Promise.withResolvers<RetentionPreview>()
    preview.mockImplementationOnce(() => late.promise)
    dispatch({ kind: "review" })
    dispatch({ kind: "leave" })
    late.resolve(impact)
    await late.promise
    expect(panel().review).toBeNull()
    dispatch({ kind: "enter" })
    await Promise.resolve()
    confirm.mockRejectedValueOnce(new Error("Settings changed"))
    dispatch({ kind: "review" })
    await Promise.resolve()
    dispatch({ kind: "confirm" })
    await Promise.resolve()
    expect(panel().problem).toBe("Settings changed")
    expect(panel().review).toBeNull()
    dispatch({ kind: "confirm" })
    expect(confirm).toHaveBeenCalledTimes(1)
  })
})

describe("choosing which events to keep", () => {
  it("inherits each kind independently and can restore one kind in one channel", async () => {
    const data = fixture()
    data.logging = { revision: 13, all: { join: "skip", mode: "skip" }, networks: { 1: { mode: "save", quit: "skip" } }, rooms: { 10: { nick: "skip" } } }
    const { dispatch, panel, saveLogging, preview, confirm } = await start(data)
    dispatch({ kind: "select", text: "room-10" })
    dispatch({ kind: "logging" })
    const row = (key: string) => panel().logging?.rows.find(r => r.key === key)
    expect(row("join")?.effective).toBe("skip")
    expect(row("quit")?.effective).toBe("skip")
    expect(row("mode")?.effective).toBe("save")
    expect(row("nick")?.effective).toBe("skip")
    expect(row("topic")?.effective).toBe("save")
    expect(panel().logging?.rows).toHaveLength(7)
    expect(panel().logging?.dirty).toBe(false)
    dispatch({ kind: "event", text: "quit-save" })
    dispatch({ kind: "event", text: "nick-inherit" })
    dispatch({ kind: "event", text: "message-skip" })
    expect(row("nick")?.effective).toBe("save")
    expect(row("quit")?.options.find(o => o.selected)?.key).toBe("quit-save")
    expect(panel().logging?.dirty).toBe(true)
    dispatch({ kind: "saveEvents" })
    expect(saveLogging).toHaveBeenCalledWith({ revision: 13, buffer: 10, rule: { quit: "save" } })
    expect(confirm).not.toHaveBeenCalled()
    expect(preview).not.toHaveBeenCalled()
    await Promise.resolve()
    expect(panel().logging).toBeNull()
    dispatch({ kind: "select", text: "room-11" })
    dispatch({ kind: "logging" })
    expect(row("quit")?.effective).toBe("save")
    expect(row("mode")?.effective).toBe("skip")
  })

  it("resets just this scope and cancels without changing the saved rule or a retention draft", async () => {
    const data = fixture()
    data.logging!.networks[1] = { part: "skip" }
    const { dispatch, panel, saveLogging } = await start(data)
    dispatch({ kind: "logging" })
    expect(panel().logging?.rows.every(r => r.options.length === 2)).toBe(true)
    dispatch({ kind: "event", text: "join-skip" })
    dispatch({ kind: "event", text: "join-save" })
    expect(panel().logging?.dirty).toBe(false)
    dispatch({ kind: "back" })
    dispatch({ kind: "select", text: "network-1" })
    dispatch({ kind: "mode", text: "limited" })
    dispatch({ kind: "count", text: "390" })
    dispatch({ kind: "logging" })
    dispatch({ kind: "resetEvents" })
    dispatch({ kind: "back" })
    expect(panel().draft.count).toBe("390")
    expect(saveLogging).not.toHaveBeenCalled()
    dispatch({ kind: "logging" })
    expect(panel().logging?.dirty).toBe(false)
    dispatch({ kind: "resetEvents" })
    dispatch({ kind: "saveEvents" })
    expect(saveLogging).toHaveBeenCalledWith({ revision: 3, network: 1, rule: {} })
  })

  it("reloads a change made on another device and ignores late replies after closing", async () => {
    const { panel, dispatch, read, saveLogging } = await start()
    const newer = fixture()
    newer.logging = { revision: 4, all: { topic: "skip" }, networks: {}, rooms: {} }
    saveLogging.mockRejectedValueOnce(Object.assign(new Error("conflict"), { status: 409 }))
    read.mockResolvedValueOnce(newer)
    dispatch({ kind: "logging" })
    dispatch({ kind: "event", text: "mode-skip" })
    dispatch({ kind: "saveEvents" })
    await vi.waitFor(() => expect(panel().problem).toContain("another device"))
    expect(panel().logging?.dirty).toBe(false)
    expect(panel().logging?.rows.find(item => item.key === "topic")?.effective).toBe("skip")
    dispatch({ kind: "event", text: "mode-skip" })
    dispatch({ kind: "saveEvents" })
    expect(saveLogging).toHaveBeenLastCalledWith({ revision: 4, rule: { mode: "skip", topic: "skip" } })
    dispatch({ kind: "leave" })
    await Promise.resolve()
    expect(panel().scope).toBeNull()
  })
})

describe("one-time event cleanup", () => {
  const available = () => {
    const data = fixture()
    data.cleanup = { id: "", state: "", total: 0, removed: 0 }
    data.logging!.all = { join: "skip", mode: "skip" }
    data.logging!.networks[1] = { mode: "save" }
    return data
  }

  it("only starts after a matching review and stops checking progress after completion", async () => {
    vi.useFakeTimers()
    try {
      const { panel, dispatch, previewCleanup, confirmCleanup, saveLogging, cleanupStatus } = await start(available())
      dispatch({ kind: "select", text: "room-10" })
      dispatch({ kind: "cleanup" })
      expect(panel().cleanup?.choices.filter(c => c.selected).map(c => c.key)).toEqual(["join"])
      dispatch({ kind: "removeEvents" })
      dispatch({ kind: "reviewCleanup" })
      await Promise.resolve()
      expect(previewCleanup).toHaveBeenCalledWith({ buffer: 10, revision: 3, kinds: ["join"], includeEarlier: false })
      expect(panel().cleanup?.review?.rows[0]).toContain("6 protected")
      expect(confirmCleanup).not.toHaveBeenCalled()
      dispatch({ kind: "back" })
      dispatch({ kind: "cleanupEarlier" })
      dispatch({ kind: "reviewCleanup" })
      await Promise.resolve()
      expect(previewCleanup).toHaveBeenLastCalledWith({ buffer: 10, revision: 3, kinds: ["join"], includeEarlier: true })
      dispatch({ kind: "removeEvents" })
      dispatch({ kind: "removeEvents" })
      expect(confirmCleanup).toHaveBeenCalledTimes(1)
      expect(confirmCleanup).toHaveBeenCalledWith({ confirmation: "single-use" })
      expect(saveLogging).not.toHaveBeenCalled()
      await vi.advanceTimersByTimeAsync(0)
      expect(panel().progress?.stop).toBeTruthy()
      await vi.advanceTimersByTimeAsync(5000)
      expect(panel().progress?.detail).toContain("17")
      expect(panel().progress?.stop).toBeNull()
      expect(cleanupStatus).toHaveBeenCalledTimes(1)
    } finally { vi.useRealTimers() }
  })

  it("recovers progress after a lost confirmation without starting cleanup twice", async () => {
    vi.useFakeTimers()
    try {
      const { panel, dispatch, confirmCleanup, cleanupStatus } = await start(available())
      dispatch({ kind: "cleanup" })
      dispatch({ kind: "reviewCleanup" })
      await Promise.resolve()
      confirmCleanup.mockRejectedValueOnce(new Error("Lost confirmation"))
      cleanupStatus.mockResolvedValueOnce({ id: "review", state: "running", total: 17, removed: 3 })
      dispatch({ kind: "removeEvents" })
      await vi.advanceTimersByTimeAsync(0)
      expect(panel().problem).toBeNull()
      expect(panel().progress).toMatchObject({ stop: "Stop cleanup", detail: "3 of 17 events deleted" })
      await vi.advanceTimersByTimeAsync(1000)
      expect(panel().progress?.title).toBe("Event cleanup complete")
      expect(confirmCleanup).toHaveBeenCalledExactlyOnceWith({ confirmation: "single-use" })
    } finally { vi.useRealTimers() }
  })

  it.each(["confirmation", "status check"])("asks for an update when the %s has a state it does not know", async place => {
    const outdated = Object.assign(new Error("Update blabbrr."), { failure: "outdated" })
    const { panel, dispatch, confirmCleanup, cleanupStatus } = await start(available())
    dispatch({ kind: "cleanup" })
    dispatch({ kind: "reviewCleanup" })
    await Promise.resolve()
    confirmCleanup.mockRejectedValueOnce(place === "confirmation" ? outdated : new Error("Lost confirmation"))
    if (place === "status check") cleanupStatus.mockRejectedValueOnce(outdated)
    dispatch({ kind: "removeEvents" })
    await vi.waitFor(() => expect(panel().busy).toBeNull())
    expect(panel()).toMatchObject({ problem: "Update blabbrr.", progress: null })
  })

  it.each(["failed", "unchanged"])("keeps the original error after a %s status check", async outcome => {
    const data = available()
    data.cleanup = { id: "previous", state: "done", total: 1, removed: 1 }
    const { panel, dispatch, confirmCleanup, cleanupStatus } = await start(data)
    dispatch({ kind: "cleanup" })
    dispatch({ kind: "reviewCleanup" })
    await Promise.resolve()
    confirmCleanup.mockRejectedValueOnce(new Error("Lost confirmation"))
    if (outcome === "failed") cleanupStatus.mockRejectedValueOnce(new Error("No status"))
    else cleanupStatus.mockResolvedValueOnce(data.cleanup)
    dispatch({ kind: "removeEvents" })
    await vi.waitFor(() => expect(panel().busy).toBeNull())
    expect(cleanupStatus).toHaveBeenCalledTimes(1)
    expect(panel().problem).toBe("Lost confirmation")
  })

  it("keeps the selected scope and discards a stale preview", async () => {
    const { panel, dispatch, previewCleanup, confirmCleanup, cleanupStatus } = await start(available())
    dispatch({ kind: "select", text: "network-1" })
    dispatch({ kind: "cleanup" })
    dispatch({ kind: "cleanupEvent", text: "join" })
    dispatch({ kind: "cleanupEvent", text: "notice" })
    dispatch({ kind: "reviewCleanup" })
    expect(previewCleanup).not.toHaveBeenCalled()
    dispatch({ kind: "cleanupEvent", text: "join" })
    dispatch({ kind: "reviewCleanup" })
    await Promise.resolve()
    confirmCleanup.mockRejectedValueOnce(Object.assign(new Error("stale"), { status: 409 }))
    dispatch({ kind: "removeEvents" })
    await vi.waitFor(() => expect(panel().problem).toContain("Review"))
    expect(panel().scope?.label).toBe("First")
    expect(panel().cleanup).toBeNull()
    expect(cleanupStatus).not.toHaveBeenCalled()
    dispatch({ kind: "removeEvents" })
    expect(confirmCleanup).toHaveBeenCalledTimes(1)
  })

  it("can stop a running job on another device and forgets late reads when Settings closes", async () => {
    vi.useFakeTimers()
    try {
      const data = available()
      data.cleanup = { id: "review", state: "running", total: 17, removed: 2 }
      const { panel, dispatch, confirmCleanup, cleanupStatus } = await start(data)
      dispatch({ kind: "cleanup" })
      expect(panel().cleanup).toBeNull()
      dispatch({ kind: "stopCleanup" })
      await Promise.resolve()
      expect(confirmCleanup).toHaveBeenCalledWith({ stop: "review" })
      dispatch({ kind: "leave" })
      await vi.advanceTimersByTimeAsync(10000)
      expect(cleanupStatus).not.toHaveBeenCalled()
      expect(panel().progress).toBeNull()
    } finally { vi.useRealTimers() }
  })
})

describe("deleting a hidden conversation", () => {
  it("offers the action only for a hidden channel or private chat and marks hidden ones in the picker", async () => {
    const data = fixture()
    const server = { ...data.rooms[0]!, id: 900, kind: "server" as const, name: "*", closed: true }
    const { dispatch, panel } = await start({ ...data, rooms: [...data.rooms, server] })
    for (const [key, offered] of [["room-10", false], ["room-12", false], ["room-13", true], ["room-900", false], ["network-1", false], ["default", false]] as const) {
      dispatch({ kind: "select", text: key })
      expect(panel().scope?.deletion ?? null, key).toEqual(offered ? {
        room: 13, title: "Hidden conversation",
        help: "You left or closed this conversation. Its history stays on the server until you delete it.",
        action: "Delete conversation and history…",
      } : null)
    }
    dispatch({ kind: "choose" })
    dispatch({ kind: "search", text: "#room3" })
    const choices = panel().picker?.choices ?? []
    expect(choices.find((choice) => choice.key === "room-13")?.summary).toBe("Hidden · 365 days · From First")
    expect(choices.find((choice) => choice.key === "room-40")?.summary).toBe("365 days · From First")
  })

  it("reads storage again after a delete and says how many deleted conversations are still being removed", async () => {
    const data = fixture()
    const { dispatch, panel, read } = await start(data)
    dispatch({ kind: "select", text: "room-13" })
    read.mockResolvedValue({ ...data, rooms: data.rooms.filter((room) => room.id !== 13), deleting: 1 })
    dispatch({ kind: "deleted" })
    await Promise.resolve()
    await Promise.resolve()
    expect(panel().saved).toBe("Conversation deleted.")
    expect(panel().scope?.label).toBe("All networks")
    expect(panel().usage).toContain("removing 1 deleted conversation")
  })
})

it("says that blabbrr needs an update when it cannot read the storage settings or the cleanup progress", async () => {
  vi.useFakeTimers()
  try {
    const outdated = Object.assign(new Error("Update blabbrr."), { failure: "outdated" })
    const data = fixture()
    data.cleanup = { id: "review", state: "running", total: 17, removed: 2 }
    const { panel, dispatch, read, cleanupStatus } = await start(data)
    cleanupStatus.mockRejectedValue(outdated)
    await vi.advanceTimersByTimeAsync(5000)
    expect(panel().problem).toBe("Update blabbrr.")
    expect(cleanupStatus).toHaveBeenCalledTimes(1)
    read.mockRejectedValue(outdated)
    dispatch({ kind: "enter" })
    await vi.advanceTimersByTimeAsync(0)
    expect(panel()).toMatchObject({ unavailable: "Storage settings did not load. Update or reload blabbrr to use them.", problem: null, retry: false, busy: null, review: null, scope: null })
    read.mockRejectedValue(new Error("The server did not answer."))
    dispatch({ kind: "enter" })
    await vi.advanceTimersByTimeAsync(0)
    expect(panel()).toMatchObject({ unavailable: null, problem: "The server did not answer.", retry: true })
  } finally { vi.useRealTimers() }
})
