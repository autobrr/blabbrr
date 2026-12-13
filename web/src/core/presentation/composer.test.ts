import { expect, it, vi } from "vitest"

import { buffer, networkPhases, type Message } from "@/protocol"

import { composerPanel, createComposer, draftReply, replyBar, replyExplanation } from "./composer"

const room = { kind: "channel", name: "#harbor", closed: false } as const
const ready = { name: "North", phase: "ready" } as const

it("offers a single way back to a conversation before accepting a draft", () => {
  for (const phase of networkPhases) {
    for (const closed of [true, false]) {
      for (const running of [true, false]) {
        for (const text of ["", " \n", "hello", "/join #lounge"]) {
          const view = composerPanel({ ...room, closed }, { ...ready, phase }, text, running)
          if (phase === "stopped") {
            expect(view).toMatchObject({ kind: "connect", note: "North is disconnected.", action: "Connect", disabled: running })
          } else if (closed) {
            expect(view).toMatchObject({ kind: "rejoin", command: "/join #harbor", action: "Join again", disabled: running })
          } else {
            expect(view).toMatchObject({ kind: "write", action: "Send message", disabled: running || !text.trim() })
            expect(view.note === null).toBe(phase === "ready")
          }
        }
      }
    }
  }
})

it("distinguishes server commands from ordinary drafts while a network reconnects", () => {
  const network = { ...ready, phase: "waiting" } as const
  for (const text of ["hello", "/me waves", "//join"]) {
    expect(composerPanel(room, network, text, false)).toMatchObject({ command: false, disabled: false, note: "North is reconnecting. What you send now goes out when it is back." })
    expect(composerPanel({ ...room, kind: "server" }, network, text, false)).toMatchObject({ command: true, label: "Command for North", action: "Run command" })
  }
  expect(composerPanel(room, ready, " /join #help", false)).toMatchObject({ command: true })
  expect(composerPanel(room, null, "hello", false).note).toContain("is connecting")
})

it("offers to attach a file only where a message can carry its link", () => {
  const taking = { limit: 25 << 20, progress: null }
  expect(composerPanel(room, ready, "", false).attach).toBeNull()
  expect(composerPanel(room, ready, "", false, { limit: 0, progress: null }).attach).toBeNull()
  expect(composerPanel(room, ready, "", false, taking).attach).toEqual({ label: "Attach a file", hint: "Attach a file, or paste or drop one" })
  expect(composerPanel({ ...room, kind: "query" }, ready, "", true, taking).attach).not.toBeNull()
  expect(composerPanel({ ...room, kind: "server" }, ready, "", false, taking).attach).toBeNull()
})

it("names the file on its way up ahead of any word on the connection", () => {
  const upload = (index: number, total: number) => ({ limit: 1, progress: { name: "cat.png", index, total } })
  expect(composerPanel(room, ready, "", false, upload(1, 1)).note).toBe("Uploading cat.png…")
  expect(composerPanel(room, ready, "", false, upload(2, 3)).note).toBe("Uploading cat.png (2 of 3)…")
  expect(composerPanel(room, { ...ready, phase: "waiting" }, "", false, upload(1, 1)).note).toBe("Uploading cat.png…")
  expect(composerPanel(room, { ...ready, phase: "waiting" }, "", false, { limit: 1, progress: null }).note).toContain("is reconnecting")
})

it("keeps the message being answered without quoting its own reply prefix", () => {
  const line: Message = { id: 4, buffer: 1, ts: 1, kind: "message", nick: "Lake", text: "River: yes", self: false, highlight: false }
  const answer = { to: 4, nick: "Lake", snippet: "River: yes" }
  expect(draftReply(line)).toEqual(answer)
  const reply = { to: 3, nick: "River", snippet: "Ready?", certainty: "explicit" } as const
  expect(draftReply({ ...line, reply })).toEqual(answer)
  expect(draftReply({ ...line, reply: { ...reply, body: "yes" } })).toEqual({ ...answer, snippet: "yes" })
  expect(replyBar.choices.map((choice) => choice.mode)).toEqual(["auto", "always", "never"])
})

it("allows one command per conversation and applies its result only to the submitted draft", async () => {
  const first = buffer.parse({ ...room, id: 3, network: 1, readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  const second = { ...first, id: 4 }
  const draft = { text: "/join #coffee", quote: "auto" } as const
  const pending = Promise.withResolvers<undefined>()
  const other = Promise.withResolvers<undefined>()
  const command = vi.fn((id: number) => id === first.id ? pending.promise : other.promise)
  const composer = createComposer({ send: vi.fn(), command, setConnected: vi.fn() })
  const clear = vi.fn()
  const clearOther = vi.fn()
  const a = composer.submit(first, null, draft, clear)
  const b = composer.submit(second, null, draft, clearOther)
  await composer.submit(first, null, draft, clear)
  expect(command).toHaveBeenCalledTimes(2)
  composer.edited(first.id)
  expect(composer.state(first.id).running).toBe(true)
  pending.reject(new Error("Too late"))
  await a
  expect(composer.state(first.id)).toEqual({ running: false, refusal: null })
  expect(clear).not.toHaveBeenCalled()
  expect(composer.state(second.id).running).toBe(true)
  other.resolve(undefined)
  await b
  expect(clearOther).toHaveBeenCalledOnce()
})

it("never consumes a draft when the room needs to be joined again", async () => {
  const closed = buffer.parse({ ...room, closed: true, id: 3, network: 1, readUpTo: 0, newest: 0, unread: 0, mentions: 0 })
  const command = vi.fn().mockResolvedValue(undefined)
  const composer = createComposer({ send: vi.fn(), command, setConnected: vi.fn() })
  const clear = vi.fn()
  await composer.submit(closed, null, { text: "/join #other", quote: "auto" }, clear)
  expect(command).not.toHaveBeenCalled()
  await composer.submit(closed, null, null, clear)
  expect(command).toHaveBeenCalledWith(closed.id, "/join #harbor")
  expect(clear).not.toHaveBeenCalled()
})

it("only describes a prefix that the channel will see", () => {
  for (const value of [undefined, "", "  "]) expect(replyExplanation(value)).toBeNull()
  const plan = replyExplanation("maple: ")
  expect(plan?.prefix).toBe("maple:")
  expect([plan?.before, plan?.prefix, plan?.after].join("")).toBe("The channel sees maple: before your text.")
})
