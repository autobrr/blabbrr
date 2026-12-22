import { describe, expect, it } from "vitest"

import { buffer, type NetworkStatus } from "@/protocol"
import { topicEditor } from "./channel"
import { roomMenu, unreadTarget } from "./sidebar"

it("walks unread conversations in both directions in sidebar order and skips closed and muted chats", () => {
  const network: NetworkStatus = { id: 4, name: "Coast", phase: "ready", nick: "owl", muted: false, revision: 1 }
  const networks = [{ ...network, id: 5 }, network]
  const chat = buffer.parse({ id: 2, network: 4, name: "#lounge", kind: "channel", readUpTo: 4, newest: 9, unread: 2, mentions: 0 })
  const buffers = [chat, { ...chat, id: 3, muted: true }, { ...chat, id: 4, closed: true }, { ...chat, id: 5, network: 5 }, { ...chat, id: 6, network: 5 }]
  expect(unreadTarget(networks, buffers, 2, false, false)).toEqual({ room: 5, after: 4 })
  expect(unreadTarget(networks, buffers, 5, false, true)?.room).toBe(2)
  expect(unreadTarget(networks, buffers, 2, false, true)?.room).toBe(6)
  expect(unreadTarget(networks, buffers.slice(0, 3), 2, false, false)).toBeNull()
})

describe("roomMenu", () => {
  const network: NetworkStatus = { id: 4, name: "Coast", phase: "ready", nick: "owl", muted: false, revision: 1 }
  const chat = buffer.parse({ id: 2, network: 4, name: "#lounge", kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  it("routes actions by the chosen room and limits settings and leave to channels", () => {
    for (const kind of ["query", "channel", "server"] as const) {
      for (const muted of [false, true]) {
        for (const mentions of [0, 1]) {
          for (const unread of [0, 1]) {
            const menu = roomMenu({ ...chat, kind, mentions, unread }, { ...network, muted }, { linkPreviews: true })
            const commands = menu.groups.flat().map((entry) => entry.command)
            expect(commands.includes("read")).toBe(unread + mentions > 0)
            expect(commands.includes("settings")).toBe(kind === "channel")
            expect(commands.includes("close")).toBe(kind === "query")
            expect(commands.includes("leave")).toBe(kind === "channel")
            expect(commands.includes("hide")).toBe(kind !== "server")
            expect(commands.at(-1) === "delete").toBe(kind !== "server")
            expect(commands.includes("delete")).toBe(kind !== "server")
            expect(menu.mute.target).toEqual(muted ? { network: 4 } : { buffer: 2 })
            expect(menu.mute.muted).toBe(!muted)
          }
        }
      }
    }
  })

  it("ends the menu of a channel or private chat with a destructive delete that opens a dialog", () => {
    for (const [kind, closed, last] of [["channel", false, ["leave", "delete"]], ["channel", true, ["leave", "delete"]], ["query", false, ["close", "delete"]], ["query", true, ["delete"]]] as const) {
      const group = roomMenu({ ...chat, kind, closed }, network, { linkPreviews: true }).groups.at(-1) ?? []
      expect(group.map((entry) => entry.command)).toEqual(last)
      expect(group.at(-1)).toMatchObject({ label: "Delete conversation and history…", destructive: true, opensDialog: true })
    }
  })

  it("turns previews back to the default after an override", () => {
    const announce = { ...chat, name: "#announce" }
    expect(roomMenu(announce, network, { linkPreviews: true }).preview.choice).toBe("on")
    expect(roomMenu({ ...announce, previews: "on" }, network, { linkPreviews: true }).preview.choice).toBeUndefined()
  })

  it("offers no preview choice for a room whose own choice it cannot read", () => {
    const commands = (previews: "on" | "unknown") => roomMenu({ ...chat, previews }, network, { linkPreviews: true })
      .groups.flat().map(entry => entry.command)
    expect(commands("unknown")).toEqual(commands("on").filter(command => command !== "hide"))
  })
})

describe("topicEditor", () => {
  it("keeps a locked topic read-only even when topic is listed in may", () => {
    const locked = topicEditor("Welcome", "New", true, ["topic"])
    expect(locked.locked).toBe(true)
    expect(locked.request).toBeNull()
    expect(topicEditor("Welcome", " New ", true, ["topic", "topicLock"]).request).toEqual({ kind: "topic", text: "New" })
  })

  it("distinguishes clearing a topic from leaving it unchanged", () => {
    expect(topicEditor("Welcome", " Welcome ", false, ["topic"]).request).toBeNull()
    expect(topicEditor("Welcome", " ", false, ["topic"]).request).toEqual({ kind: "topic", text: "" })
  })
})
