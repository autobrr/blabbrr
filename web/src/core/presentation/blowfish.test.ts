import { expect, it } from "vitest"

import { buffer, message, type NetworkStatus } from "@/protocol"

import { blowfishForm, blowfishMark, blowfishTitle, secrecyTag, takesBlowfish } from "./blowfish"
import { commandSuggestions, recallable } from "./command"
import { actions } from "./commands"
import { composerPanel } from "./composer"
import { roomMenu } from "./sidebar"

const network: NetworkStatus = { id: 4, name: "Coast", phase: "ready", nick: "owl", muted: false, revision: 1 }
const channel = buffer.parse({ id: 2, network: 4, name: "#vault", kind: "channel", readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
const chat = { ...channel, id: 3, name: "zeph", kind: "query" } as const
const line = { id: 1, buffer: 2, ts: 0, kind: "message", nick: "zeph", text: "hello" } as const

it("reads how a room is keyed and how a line arrived, and ignores values it does not know", () => {
  expect(channel.cipher).toBeUndefined()
  expect(buffer.parse({ ...channel, cipher: "cbc" }).cipher).toBe("cbc")
  expect(buffer.parse({ ...channel, cipher: "rot13" }).cipher).toBeUndefined()
  expect(message.parse(line).secrecy).toBeUndefined()
  expect(message.parse({ ...line, secrecy: "plain" }).secrecy).toBe("plain")
  expect(message.parse({ ...line, secrecy: "loud" }).secrecy).toBeUndefined()
  expect(secrecyTag(message.parse(line))).toBeNull()
  expect(secrecyTag({ secrecy: "plain" })?.label).toBe("not encrypted")
  expect(secrecyTag({ secrecy: "sealed" })?.label).toBe("not decrypted")
  expect(blowfishMark("ecb")).toBe("Blowfish key saved, ECB mode")
})

it("writes the command that saves a key for a room in the chosen mode", () => {
  const empty = blowfishForm(channel, "", null, null)
  expect(blowfishTitle(channel.name)).toBe("Blowfish key for #vault")
  expect(empty).toMatchObject({ mode: "cbc", error: null, remove: null, exchange: null })
  expect(empty.save.command).toBeNull()
  expect(empty.status).toContain("not encrypted")
  expect(empty.limits).toContain("/topic+")
  expect(blowfishForm(channel, "hunter2", null, null).save.command).toBe("/setkey #vault cbc:hunter2")
  expect(blowfishForm(channel, "two words", "ecb", null).save.command).toBe("/setkey #vault ecb:two words")
  expect(blowfishForm(channel, "  two  words ", "ecb", null)).toMatchObject({ error: null, save: { command: "/setkey #vault ecb:two  words" } })
  expect(blowfishForm(channel, "   ", null, null)).toMatchObject({ error: null, save: { command: null } })
  expect(blowfishForm(channel, "hunter2", null, "save")).toMatchObject({ busy: true, save: { label: "Saving…", command: null } })
  expect(empty.busy).toBe(false)
})

it("refuses a key that other clients could not type or use", () => {
  for (const [key, mode, problem] of [
    ["one\ntwo", "cbc", "A key is one line."],
    ["k".repeat(57), "ecb", "A key in ECB mode can be at most 56 bytes long."],
    ["ö".repeat(29), "ecb", "A key in ECB mode can be at most 56 bytes long."],
  ] as const) {
    expect(blowfishForm(channel, key, mode, null)).toMatchObject({ error: problem, save: { command: null } })
  }
  expect(blowfishForm(channel, "k".repeat(56), "ecb", null).error).toBeNull()
  expect(blowfishForm(channel, "ö".repeat(28), "ecb", null).error).toBeNull()
  expect(blowfishForm(channel, "k".repeat(80), "cbc", null).save.command).toBe("/setkey #vault cbc:" + "k".repeat(80))
})

it("keeps a saved key until a new one is typed, and asks for it again before changing the mode", () => {
  const keyed = { ...channel, cipher: "ecb" } as const
  const saved = blowfishForm(keyed, "", null, null)
  expect(saved).toMatchObject({ mode: "ecb", error: null, placeholder: "Saved. Type a new one to change it.", remove: { label: "Remove key", command: "/delkey #vault" } })
  expect(saved.status).toContain("ECB mode")
  expect(saved.save.command).toBeNull()
  expect(blowfishForm(keyed, "", "cbc", null)).toMatchObject({ error: "Type the key again to change its mode.", save: { command: null } })
  expect(blowfishForm(keyed, "hunter2", "cbc", null).save.command).toBe("/setkey #vault cbc:hunter2")
  expect(blowfishForm(keyed, "", null, "remove")).toMatchObject({ save: { label: "Save key" }, remove: { label: "Removing…", command: null } })
})

it("offers a key exchange only with one person", () => {
  const fresh = blowfishForm(chat, "", null, null)
  expect(fresh.exchange).toMatchObject({ label: "Exchange a key", command: "/keyx zeph" })
  expect(fresh.limits).not.toContain("/topic+")
  expect(blowfishForm({ ...chat, cipher: "cbc" }, "", null, null).exchange?.label).toBe("Exchange a new key")
  expect(blowfishForm(chat, "", null, "exchange")).toMatchObject({ save: { label: "Save key", command: null }, exchange: { label: "Asking…", command: null } })
})

it("takes the mode from a key written the way other clients write it, and reads that prefix only once", () => {
  const typed = (text: string, chosen: "cbc" | "ecb" | null = null) => {
    const { mode, modes, save } = blowfishForm(channel, text, chosen, null)
    return { mode, command: save.command, after: Object.fromEntries(modes.map((choice) => [choice.value, choice.typed])) }
  }
  expect(typed("ECB:hunter2")).toEqual({ mode: "ecb", command: "/setkey #vault ecb:hunter2", after: { cbc: "cbc:hunter2", ecb: "ecb:hunter2" } })
  expect(typed("cbc:hunter2", "ecb")).toMatchObject({ mode: "cbc", command: "/setkey #vault cbc:hunter2" })
  expect(typed("hunter2", "ecb")).toEqual({ mode: "ecb", command: "/setkey #vault ecb:hunter2", after: { cbc: "hunter2", ecb: "hunter2" } })
  expect(typed("aes:hunter2")).toMatchObject({ mode: "cbc", command: "/setkey #vault cbc:aes:hunter2" })
  expect(typed("cbc:")).toMatchObject({ mode: "cbc", command: null })
  expect(typed(" cbc: hunter2 ", "ecb")).toEqual({ mode: "cbc", command: "/setkey #vault cbc:hunter2", after: { cbc: "cbc: hunter2 ", ecb: "ecb: hunter2 " } })
  const doubled = typed("cbc:ecb:kept")
  expect(doubled).toMatchObject({ mode: "cbc", command: "/setkey #vault cbc:ecb:kept" })
  const flipped = typed(doubled.after.ecb ?? "", "ecb")
  expect(flipped).toMatchObject({ mode: "ecb", command: "/setkey #vault ecb:ecb:kept" })
  expect(typed(flipped.after.cbc ?? "", "cbc")).toEqual(doubled)
  expect(blowfishForm({ ...channel, cipher: "ecb" }, "cbc:", null, null).error).toBe("Type the key again to change its mode.")
})

it("offers the key from a channel or a private chat that is open, and from nowhere else", () => {
  for (const kind of ["query", "channel", "server"] as const) {
    for (const closed of [false, true]) {
      const room = { ...channel, kind, closed }
      const offered = kind !== "server" && !closed
      expect(takesBlowfish(room, true)).toBe(offered)
      expect(takesBlowfish(room, false)).toBe(false)
      const entry = roomMenu(room, network, { linkPreviews: true, blowfish: true }).groups.flat().find((item) => item.command === "blowfish")
      expect(entry).toEqual(offered ? { command: "blowfish", label: "Blowfish key", destructive: false, opensDialog: true } : undefined)
      expect(roomMenu(room, network, { linkPreviews: true }).groups.flat().find((item) => item.command === "blowfish")).toBeUndefined()
    }
  }
  const score = (value: string, query: string) => (value.includes(query) ? 1 : 0)
  expect(actions(score, "encrypt", false, true, null).map((action) => action.key)).toEqual(["blowfish", "history"])
  expect(actions(score, "encrypt", true, false, null).map((action) => action.key)).toEqual(["history"])
})

it("says in the message box that a keyed room is encrypted", () => {
  const ready = { name: "Coast", phase: "ready" } as const
  expect(composerPanel(channel, ready, "", false)).toMatchObject({ placeholder: "Message #vault", label: "Message #vault" })
  expect(composerPanel({ ...channel, cipher: "cbc" }, ready, "", false)).toMatchObject({ placeholder: "Message #vault with Blowfish", label: "Message #vault with Blowfish" })
})

it("suggests the key commands and never brings a typed key back", () => {
  expect(commandSuggestions("/setk", "channel")).toEqual([["/setkey", "[nick or #channel] [cbc:]key", "Save a Blowfish key for a conversation."]])
  expect(commandSuggestions("/key", "server").map(([name]) => name)).toEqual(["/keyx"])
  expect(commandSuggestions("/topic", "channel").map(([name]) => name)).toEqual(["/topic", "/topic+"])
  expect(commandSuggestions("/topic", "query")).toEqual([])
  expect(commandSuggestions("/", "channel", false).map(([name]) => name).filter((name) => ["/topic+", "/setkey", "/delkey", "/keyx"].includes(name))).toEqual([])
  expect(commandSuggestions("/topic", "channel", false).map(([name]) => name)).toEqual(["/topic"])
  for (const typed of ["/setkey hunter2", "/SETKEY #vault cbc:hunter2", "/setkey zeph hunter2", "/delkey", "/keyx zeph", "/setkye hunter2"]) {
    for (const room of ["channel", "query", "server"]) expect(recallable(typed, room)).toBe(false)
  }
  expect(recallable("/topic+ the plan", "channel")).toBe(true)
})
